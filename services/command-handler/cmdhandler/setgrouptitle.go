package cmdhandler

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// setGroupTitleMaxLen matches Telegram's own setChatTitle limit (1-128
// characters) — checked here so an over-length title is rejected before
// ever reaching action-worker, rather than surfacing as an opaque Telegram
// 400 error later.
const setGroupTitleMaxLen = 128

// validGroupTitle trims and validates a raw /setgrouptitle argument —
// factored out as a pure function (no Handler/context dependency) so the
// 1-128-char boundary can be unit-tested directly, same reasoning as
// permissionsForChatAdmin (adminreload.go) being pulled out of its own
// handler.
func validGroupTitle(raw string) (title string, ok bool) {
	title = strings.TrimSpace(raw)
	if title == "" || len([]rune(title)) > setGroupTitleMaxLen {
		return "", false
	}
	return title, true
}

// handleSetGroupTitleCommand renames the group itself via
// models.ActionSetGroupTitle (plan 083) — not to be confused with
// handleSetTitleCommand (settitle.go), which sets a target USER's custom
// nickname. Fire-and-forget, same optimistic-confirmation shape as the 9
// moderation actions plan 080 added confirmations for (models.ActionBan
// etc.) — command-handler doesn't wait for action-worker's actual Telegram
// result before confirming.
func (h *Handler) handleSetGroupTitleCommand(ctx context.Context, event models.CommandEvent) {
	title, ok := validGroupTitle(event.Args)
	if !ok {
		// Info, not Debug — this project's default LOG_LEVEL is Info, so a
		// Debug-only line here would leave this silently invisible (same
		// reasoning as settitle.go's own empty-title skip).
		h.log.Info("setgrouptitle: invalid title — skipping",
			logger.Int64("group_id", event.ChatID),
			logger.Int64("user_id", event.UserID),
		)
		h.cleanupCommandMessage(ctx, event)
		return
	}

	act := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSetGroupTitle, Reason: title}
	h.publishBestEffort(ctx, act.ActionSubject(), act)

	lang := h.langFor(ctx, event.ChatID)
	confirm := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.setgrouptitle_confirm", title)}
	h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)

	h.cleanupCommandMessage(ctx, event)
}
