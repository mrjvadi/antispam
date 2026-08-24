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
	lang := h.langFor(ctx, event.ChatID)

	if title == "" {
		// Answer instead of vanishing. An admin who types «لقب» with no
		// text got nothing at all before — no reply, no error, just
		// silence — which reads as the bot being broken rather than as a
		// command that needs an argument (2026-08-22 user request).
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.settitle_usage"))
		return
	}

	if allowed, reasonKey := h.mayTitleTarget(ctx, event.ChatID, event.UserID, targetID); !allowed {
		h.replyAndCleanup(ctx, event, locale.T(lang, reasonKey))
		return
	}

	if err := h.settings.SetUserTitle(ctx, event.ChatID, targetID, event.UserID, title); err != nil {
		h.log.Error("settitle: failed to save", logger.Error(err))
		return
	}

	confirm := models.ActionRequest{
		GroupID: event.ChatID,
		Action:  models.ActionSendMessage,
		Reason:  locale.T(lang, "cmd.settitle_confirm", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)), title),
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
