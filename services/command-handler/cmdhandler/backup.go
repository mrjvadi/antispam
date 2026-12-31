package cmdhandler

import (
	"context"
	"fmt"
	"html"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

func htmlEscape(s string) string   { return html.EscapeString(s) }
func htmlUnescape(s string) string { return html.UnescapeString(s) }

// telegramTextLimit is the Bot API's hard cap for one sendMessage's text —
// /backup's output is checked against it so a heavily-configured group's
// export falls back to a file upload (models.ActionSendDocument, added
// 2026-08-29) instead of silently truncating or failing.
const telegramTextLimit = 4096

// handleBackupCommand exports the group's current settings as a
// checksummed, versioned JSON blob (plan 008 §8.9) — Mongo configuration
// only, never Redis runtime state or any secret/token (Settings carries
// none). Admins/Filters/Exemptions/Titles: see groupsettings.Backup's own
// doc comment for exactly what is and isn't included.
func (h *Handler) handleBackupCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	snap, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.backup_failed"))
		return
	}

	backup, err := groupsettings.NewBackup(event.ChatID, snap.Version, snap.Settings, event.UserID)
	if err != nil {
		h.log.Warn("backup: build failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.backup_failed"))
		return
	}
	blob, err := backup.Marshal()
	if err != nil {
		h.log.Warn("backup: marshal failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.backup_failed"))
		return
	}

	text := "<pre>" + htmlEscape(blob) + "</pre>"
	if len(text) > telegramTextLimit {
		// 2026-08-29 explicit user request ("حجم فایل تنظیمات بیشتر از
		// محدودیت پیام تلگرامه، فایلش کنه بفرسته") — the follow-up this
		// file's own telegramTextLimit doc comment had flagged since this
		// command was first built: send the raw (unescaped — a file needs
		// no HTML entity-escaping) JSON as an uploaded .json document
		// instead of failing outright. MaxDocumentContentBytes is checked
		// too, separately from telegramTextLimit: a group config large
		// enough to blow past Telegram's own ~50MB document cap, or even
		// just this project's own NATS-payload-safe ceiling, still needs
		// an honest error rather than a publish that silently never
		// leaves this service.
		if len(blob) > models.MaxDocumentContentBytes {
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.backup_too_large"))
			return
		}
		// Audit before the export leaves: an unaudited settings export
		// must not happen, not merely be reported after the fact.
		if err := h.auditRequired(ctx, pgstore.AuditEntry{
			GroupID: event.ChatID, ActorID: event.UserID, Action: "backup",
			Reason: "settings exported as file (too large for a text message)", Metadata: map[string]any{"version": snap.Version},
		}); err != nil {
			h.replyAndCleanup(ctx, event, auditFailureText(lang))
			return
		}
		doc := models.ActionRequest{
			GroupID: event.ChatID, Action: models.ActionSendDocument,
			Reason:           locale.T(lang, "cmd.backup_file_caption"),
			DocumentContent:  []byte(blob),
			DocumentFilename: fmt.Sprintf("backup_%d_v%d.json", event.ChatID, snap.Version),
		}
		h.publishBestEffort(ctx, doc.ActionSubject(), doc)
		h.cleanupCommandMessage(ctx, event)
		return
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "backup",
		Reason: "settings exported", Metadata: map[string]any{"version": snap.Version},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}
	reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)
	h.cleanupCommandMessage(ctx, event)
}

// handleRestoreCommand previews (bare /restore) or applies (/restore
// confirm) restoring a backup — always a reply to a message containing
// the backup JSON (typically /backup's own output, forwarded or
// resent). Preview-before-apply is mandatory (plan 008 §8.9): a bare
// /restore only ever computes and shows a diff, never mutates anything.
func (h *Handler) handleRestoreCommand(ctx context.Context, event models.CommandEvent) error {
	lang := h.langFor(ctx, event.ChatID)
	raw := replySourceText(event)
	if raw == "" {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.restore_no_backup"))
		return nil
	}

	backup, err := groupsettings.ParseBackup(raw)
	if err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.restore_invalid", err.Error()))
		return nil
	}
	if backup.GroupID != event.ChatID {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.restore_wrong_group"))
		return nil
	}

	snap, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		return err
	}

	diffs, err := groupsettings.DiffBackup(snap.Settings, backup.Settings)
	if err != nil {
		return err
	}
	if len(diffs) == 0 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.restore_no_changes"))
		return nil
	}

	confirm := strings.TrimSpace(strings.ToLower(event.Args)) == "confirm"
	if !confirm {
		lines := make([]string, 0, len(diffs))
		for _, d := range diffs {
			lines = append(lines, fmt.Sprintf("%s: %s → %s", d.Field, truncateDiffValue(d.From), truncateDiffValue(d.To)))
		}
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.restore_preview", len(diffs), strings.Join(lines, "\n")))
		return nil
	}

	before := snap.Version
	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		*s = backup.Settings
	})
	if err != nil {
		return err
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "restore",
		Reason: fmt.Sprintf("restored settings from backup (source version %d)", backup.SourceVersion),
		Metadata: map[string]any{
			"version_before":   before,
			"version_after":    after.Version,
			"backup_source_at": backup.ExportedAt,
			"fields_changed":   len(diffs),
		},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return nil
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.restore_done", len(diffs)))
	return nil
}

// replySourceText pulls the backup JSON out of whatever /restore replied
// to — the replied message's own text (where /backup's output actually
// lives; ReplyCaption only applies to a media message) falling back to
// the command's own args for a manual paste. /backup always sends plain
// text wrapped in <pre>, so this strips that wrapper back off.
func replySourceText(event models.CommandEvent) string {
	src := event.ReplyText
	if src == "" {
		src = event.ReplyCaption
	}
	if src == "" {
		src = strings.TrimSpace(event.Args)
	}
	src = strings.TrimPrefix(src, "<pre>")
	src = strings.TrimSuffix(src, "</pre>")
	return htmlUnescape(strings.TrimSpace(src))
}

func truncateDiffValue(s string) string {
	const max = 60
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
