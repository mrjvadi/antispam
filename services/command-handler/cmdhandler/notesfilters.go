package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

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
	h.reply(ctx, event.ChatID, fmt.Sprintf(locale.T(lang, "cmd.note_saved"), trigger))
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
	h.reply(ctx, event.ChatID, fmt.Sprintf(locale.T(lang, "cmd.notes_list"), strings.Join(triggers, "\n")))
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

// ── Filters (Rose §6.1 / DigiAnti's کلمات فیلتر — phase 3I) ─────────────────
// Matching logic lives in message-analyzer/filters.go; this file only
// manages the trigger→content list itself.

func (h *Handler) handleSaveFilterCommand(ctx context.Context, event models.CommandEvent) {
	defer h.cleanupCommand(ctx, event)

	trigger, content, ok := splitTriggerContent(event.Args)
	if !ok {
		return
	}
	if _, err := h.settings.SaveFilter(ctx, event.ChatID, trigger, content, event.UserID); err != nil {
		h.log.Error("save filter failed", logger.Error(err))
		return
	}
	lang := h.resolveLang(ctx, event.ChatID)
	h.reply(ctx, event.ChatID, fmt.Sprintf(locale.T(lang, "cmd.filter_saved"), trigger))
}

func (h *Handler) handleStopFilterCommand(ctx context.Context, event models.CommandEvent) {
	defer h.cleanupCommand(ctx, event)

	trigger := strings.TrimSpace(event.Args)
	if trigger == "" {
		return
	}
	_, _ = h.settings.DeleteFilter(ctx, event.ChatID, trigger)
	h.reply(ctx, event.ChatID, locale.T(h.resolveLang(ctx, event.ChatID), "cmd.filter_stopped"))
}

func (h *Handler) handleListFiltersCommand(ctx context.Context, event models.CommandEvent) {
	defer h.cleanupCommand(ctx, event)

	lang := h.resolveLang(ctx, event.ChatID)
	docs, err := h.settings.ListFilters(ctx, event.ChatID)
	if err != nil || len(docs) == 0 {
		h.reply(ctx, event.ChatID, locale.T(lang, "cmd.filters_empty"))
		return
	}
	triggers := make([]string, 0, len(docs))
	for _, d := range docs {
		triggers = append(triggers, "▫️ "+d.Trigger)
	}
	h.reply(ctx, event.ChatID, fmt.Sprintf(locale.T(lang, "cmd.filters_list"), strings.Join(triggers, "\n")))
}
