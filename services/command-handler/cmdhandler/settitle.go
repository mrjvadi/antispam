package cmdhandler

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// handleSetTitleCommand sets a target user's custom title/nickname shown in
// /info ("لقب کاربر"). Usage: reply to the user with "/settitle <title>", or
// "/settitle @username <title>" / "/settitle <user_id> <title>" without a
// reply — in the latter two forms the first token is the target (consumed
// by resolveTarget) and everything after it is the title text.
func (h *Handler) handleSetTitleCommand(ctx context.Context, event models.CommandEvent) {
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil {
		h.log.Warn("settitle: cannot resolve target", logger.Error(err), logger.Int64("group_id", event.ChatID))
		return
	}

	title := strings.TrimSpace(event.Args)
	if event.TargetID == 0 {
		// No reply — the first token was the target, not part of the title.
		fields := strings.Fields(title)
		if len(fields) > 1 {
			title = strings.TrimSpace(strings.Join(fields[1:], " "))
		} else {
			title = ""
		}
	}
	if title == "" {
		// Info, not Debug — this project's default LOG_LEVEL is Info, so a
		// Debug-only line here left no visible trace unless LOG_LEVEL=debug
		// was explicitly set.
		h.log.Info("settitle: empty title — skipping", logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		return
	}

	if err := h.settings.SetUserTitle(ctx, event.ChatID, targetID, event.UserID, title); err != nil {
		h.log.Error("settitle: failed to save", logger.Error(err))
		return
	}

	lang := locale.DefaultLang
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		lang = locale.Lang(snap.Settings.Language)
	}

	confirm := models.ActionRequest{
		GroupID: event.ChatID,
		Action:  models.ActionSendMessage,
		Reason:  locale.T(lang, "cmd.settitle_confirm", title),
	}
	h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)

	cleanup := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}
