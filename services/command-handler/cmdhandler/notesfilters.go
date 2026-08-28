package cmdhandler

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// mediaTypeLockName maps dispatcher's own media-type strings (detectMedia/
// replyMediaIdentity's "photo"/"document"/...) to their enumwords
// lock_name key, when it differs from the media type string itself —
// today only "document", whose lock_name key is "files" (matching
// /lock فایل, not /lock document). Everything else is identical, so this
// map only needs the one exception, not a full 8-entry table.
var mediaTypeLockName = map[string]string{"document": "files"}

// mediaTypeDisplayName renders a dispatcher media-type string as a
// localized word. Found 2026-08-18 on review: cmd.media_type_* in
// settings/fa.json/en.json duplicated words already registered under
// enumwords' lock_name catalog (e.g. cmd.media_type_photo == lock_name
// "photo") — same word hand-maintained twice. Falls back to the old
// cmd.media_type_<type> locale key for a media type with no lock_name
// equivalent, so nothing breaks if dispatcher ever reports a type this
// catalog hasn't been taught yet.
func mediaTypeDisplayName(lang locale.Lang, mediaType string) string {
	key := mediaType
	if mapped, ok := mediaTypeLockName[mediaType]; ok {
		key = mapped
	}
	if word, ok := enumwords.DisplayWord("lock_name", string(lang), key); ok {
		return word
	}
	return locale.TPlain(lang, "cmd.media_type_"+mediaType)
}

// resolveLang reads a group's configured language, falling back to
// locale.DefaultLang on any lookup failure — the same inline pattern
// handleSetTitleCommand/handleExemptCommand already use, factored out
// here since this file adds six more call sites for it.
func (h *Handler) resolveLang(ctx context.Context, groupID int64) locale.Lang {
	if snap, err := h.settings.Get(ctx, groupID); err == nil {
		return locale.Lang(snap.Settings.Language)
	}
	return locale.DefaultLang
}

// reply publishes a plain text message to the group — used by every
// notes/filters confirmation below.
func (h *Handler) reply(ctx context.Context, groupID int64, text string) {
	req := models.ActionRequest{GroupID: groupID, Action: models.ActionSendMessage, Reason: text}
	h.publishBestEffort(ctx, req.ActionSubject(), req)
}

// cleanupCommand deletes the invoking command message — the same
// fire-and-forget pair every command handler in this package ends with.
func (h *Handler) cleanupCommand(ctx context.Context, event models.CommandEvent) {
	cleanup := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}

// splitTriggerContent parses "<trigger> <content...>" for /save and
// /filter — trigger is the first whitespace-delimited token (notes are
// single-word triggers, matching Rose's own convention), content is
// everything after it. ok is false when either half is missing.
func splitTriggerContent(args string) (trigger, content string, ok bool) {
	args = strings.TrimSpace(args)
	if args == "" {
		return "", "", false
	}
	fields := strings.Fields(args)
	trigger = fields[0]
	content = strings.TrimSpace(strings.TrimPrefix(args, trigger))
	if content == "" {
		return "", "", false
	}
	return trigger, content, true
}

// ── Notes (Rose §6.2 / DigiAnti's پاسخ‌های خودکار — phase 3I) ───────────────
// Manual /get retrieval only this pass; the #trigger hashtag-retrieval
// form is a follow-up, not built here.

func (h *Handler) handleSaveNoteCommand(ctx context.Context, event models.CommandEvent) {
	defer h.cleanupCommand(ctx, event)

	trigger, content, ok := splitTriggerContent(event.Args)
	if !ok {
		return
	}
	if err := h.mongo.SaveNote(ctx, event.ChatID, trigger, content, event.UserID); err != nil {
		h.log.Error("save note failed", logger.Error(err))
		return
	}
	lang := h.resolveLang(ctx, event.ChatID)
	h.reply(ctx, event.ChatID, locale.TSafeHTML(lang, "cmd.note_saved", trigger))
}

func (h *Handler) handleGetNoteCommand(ctx context.Context, event models.CommandEvent) {
	defer h.cleanupCommand(ctx, event)

	trigger := strings.TrimSpace(event.Args)
	if trigger == "" {
		return
	}
	lang := h.resolveLang(ctx, event.ChatID)
	content, found, err := h.mongo.GetNote(ctx, event.ChatID, trigger)
	if err != nil || !found {
		h.reply(ctx, event.ChatID, locale.T(lang, "cmd.note_not_found"))
		return
	}
	h.reply(ctx, event.ChatID, content)
}

func (h *Handler) handleListNotesCommand(ctx context.Context, event models.CommandEvent) {
	defer h.cleanupCommand(ctx, event)

	lang := h.resolveLang(ctx, event.ChatID)
	docs, err := h.mongo.ListNotes(ctx, event.ChatID)
	if err != nil || len(docs) == 0 {
		h.reply(ctx, event.ChatID, locale.T(lang, "cmd.notes_empty"))
		return
	}
	triggers := make([]string, 0, len(docs))
	for _, d := range docs {
		triggers = append(triggers, "▫️ "+d.Trigger)
	}
	h.reply(ctx, event.ChatID, locale.TSafeHTML(lang, "cmd.notes_list", strings.Join(triggers, "\n")))
}

func (h *Handler) handleClearNoteCommand(ctx context.Context, event models.CommandEvent) {
	defer h.cleanupCommand(ctx, event)

	trigger := strings.TrimSpace(event.Args)
	if trigger == "" {
		return
	}
	_ = h.mongo.DeleteNote(ctx, event.ChatID, trigger)
	h.reply(ctx, event.ChatID, locale.T(h.resolveLang(ctx, event.ChatID), "cmd.note_cleared"))
}

// ── Filters (DigiAnti's کلمات فیلتر — a block-word list, not an
// auto-reply; see groupsettings.FilterEntry's own doc comment for why
// this was corrected 2026-08-13) ─────────────────────────────────────────
// Matching/deletion logic lives in message-analyzer/filters.go; this file
// only manages the blocked-word list itself. Unlike /save (notes), a
// filter takes no separate content — the whole argument is the word or
// phrase to block.

func (h *Handler) handleSaveFilterCommand(ctx context.Context, event models.CommandEvent) {
	defer h.cleanupCommand(ctx, event)

	lang := h.resolveLang(ctx, event.ChatID)
	if event.ReplyMediaUniqueID != "" && event.ReplyMediaType != "" {
		if _, err := h.settings.SaveMediaFilter(ctx, event.ChatID, event.ReplyMediaUniqueID, event.ReplyMediaType, event.UserID); err != nil {
			h.log.Error("save media filter failed", logger.Error(err))
			return
		}
		h.reply(ctx, event.ChatID, locale.T(lang, "cmd.media_filter_saved", mediaTypeDisplayName(lang, event.ReplyMediaType)))
		return
	}

	trigger := strings.TrimSpace(event.Args)
	if trigger == "" {
		h.reply(ctx, event.ChatID, locale.T(lang, "cmd.filter_usage"))
		return
	}
	_, alreadyExisted, err := h.settings.SaveFilter(ctx, event.ChatID, trigger, event.UserID)
	if err != nil {
		h.log.Error("save filter failed", logger.Error(err))
		return
	}
	if alreadyExisted {
		h.reply(ctx, event.ChatID, locale.TSafeHTML(lang, "cmd.filter_already_exists", trigger))
		return
	}
	h.reply(ctx, event.ChatID, locale.TSafeHTML(lang, "cmd.filter_saved", trigger))
}

func (h *Handler) handleStopFilterCommand(ctx context.Context, event models.CommandEvent) {
	defer h.cleanupCommand(ctx, event)

	lang := h.resolveLang(ctx, event.ChatID)
	if event.ReplyMediaUniqueID != "" {
		_, _ = h.settings.DeleteMediaFilter(ctx, event.ChatID, event.ReplyMediaUniqueID)
		h.reply(ctx, event.ChatID, locale.T(lang, "cmd.media_filter_stopped"))
		return
	}

	trigger := strings.TrimSpace(event.Args)
	if trigger == "" {
		h.reply(ctx, event.ChatID, locale.T(lang, "cmd.stop_filter_usage"))
		return
	}
	_, _ = h.settings.DeleteFilter(ctx, event.ChatID, trigger)
	h.reply(ctx, event.ChatID, locale.T(lang, "cmd.filter_stopped"))
}

// handleClearFiltersCommand implements /clearfilters (plan 089 Phase 2
// continued, DigiAnti's پاکسازی فیلتری‌ها) — removes every text filter in
// the group at once, distinct from /stop's single-trigger removal.
func (h *Handler) handleClearFiltersCommand(ctx context.Context, event models.CommandEvent) {
	defer h.cleanupCommand(ctx, event)

	lang := h.resolveLang(ctx, event.ChatID)
	snap, err := h.settings.Get(ctx, event.ChatID)
	count := 0
	if err == nil {
		count = len(snap.Settings.Filters)
	}
	if _, err := h.settings.ClearFilters(ctx, event.ChatID); err != nil {
		h.log.Error("clearfilters: failed", logger.Error(err))
		return
	}
	h.reply(ctx, event.ChatID, locale.T(lang, "cmd.clearfilters_done", count))
}

func (h *Handler) handleListFiltersCommand(ctx context.Context, event models.CommandEvent) {
	defer h.cleanupCommand(ctx, event)

	lang := h.resolveLang(ctx, event.ChatID)
	docs, err := h.settings.ListFilters(ctx, event.ChatID)
	mediaDocs, mediaErr := h.settings.ListMediaFilters(ctx, event.ChatID)
	if err != nil || mediaErr != nil || (len(docs) == 0 && len(mediaDocs) == 0) {
		h.reply(ctx, event.ChatID, locale.T(lang, "cmd.filters_empty"))
		return
	}
	triggers := make([]string, 0, len(docs))
	for _, d := range docs {
		triggers = append(triggers, "▫️ "+d.Trigger)
	}
	for _, d := range mediaDocs {
		triggers = append(triggers, "▫️ "+locale.TPlain(lang, "cmd.media_filter_list_item", mediaTypeDisplayName(lang, d.MediaType)))
	}
	h.reply(ctx, event.ChatID, locale.TSafeHTML(lang, "cmd.filters_list", strings.Join(triggers, "\n")))
}
