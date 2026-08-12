package cmdhandler

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// handleWarn adds a warn to DB, checks threshold, and auto-bans if exceeded.
func (h *Handler) handleWarn(ctx context.Context, event models.CommandEvent, targetID int64) error {
	reason := event.Args
	if reason == "" {
		reason = "warned by admin"
	}

	warnCount, err := h.pg.AddWarn(ctx, event.ChatID, targetID, event.UserID, reason)
	if err != nil {
		return fmt.Errorf("AddWarn: %w", err)
	}

	// Get group warn limit (default 3) and language
	warnLimit := 3
	lang := locale.DefaultLang
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		warnLimit = snap.Settings.WarnLimit
		lang = locale.Lang(snap.Settings.Language)
	}

	if warnCount >= int64(warnLimit) {
		// Auto-ban: exceeded warn limit
		h.log.Warn("warn limit reached — auto-banning",
			logger.Int64("user_id", targetID),
			logger.Int64("group_id", event.ChatID),
			logger.Int64("warn_count", warnCount),
		)
		req := models.ActionRequest{
			GroupID: event.ChatID,
			UserID:  targetID,
			Action:  models.ActionBan,
			Reason:  fmt.Sprintf("auto-ban: %d/%d warns exceeded", warnCount, warnLimit),
		}
		h.publishBestEffort(ctx, req.ActionSubject(), req)

		// ActionBan itself sends no Telegram-facing message (Reason above is
		// audit-only) — same confirmation the manual /ban command now sends,
		// so an auto-ban isn't any less visible than an admin-issued one.
		confirm := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.mod_ban_done", targetID)}
		h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)
	} else {
		// Send warning message in group
		req := models.ActionRequest{
			GroupID:   event.ChatID,
			UserID:    targetID,
			MessageID: event.MessageID,
			Action:    models.ActionWarn,
			Reason:    locale.T(lang, "cmd.warn_notice", targetID, warnCount, warnLimit, reason),
		}
		h.publishBestEffort(ctx, req.ActionSubject(), req)
	}

	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: targetID,
		ActorID:  event.UserID,
		Action:   "warn",
		Reason:   reason,
		Metadata: map[string]any{"warn_count": warnCount, "warn_limit": warnLimit},
	})

	return nil
}
