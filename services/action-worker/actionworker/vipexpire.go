package actionworker

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// handleVIPExpireTask is the durable-scheduler handler for
// models.TaskTypeVIPExpire (plan 089 Phase 2 continued, 2026-08-16,
// DigiAnti's تنظیم ویژه X Y — a time-limited VIP grant). Unlike
// captcha_timeout/night_mode_check, this touches no Telegram API at all —
// VIP is purely a groupsettings.Store concept (Rule-Engine immunity, no
// admin power), so expiry is just RemoveVIP. Idempotent by construction:
// removing a user who already isn't VIP (e.g. an admin manually ran
// /removevip before the timer fired) is a documented no-op on
// RemoveVIP itself, not special-cased here.
func (w *Worker) handleVIPExpireTask(ctx context.Context, payload []byte) error {
	var t models.VIPExpireTask
	if err := json.Unmarshal(payload, &t); err != nil {
		return fmt.Errorf("unmarshal vip_expire task: %w", err)
	}
	req := models.ActionRequest{GroupID: t.GroupID, UserID: t.UserID, Action: models.ActionSendMessage,
		Reason: "vip grant expired", Producer: "scheduler/vip-expire",
		DecisionID: fmt.Sprintf("vip-expire:%d:%d", t.GroupID, t.UserID)}
	w.logActionStart(req)
	if w.settings == nil {
		w.logActionEnd(req, "retry", errAuditUnavailable)
		return errAuditUnavailable
	}
	if _, err := w.settings.RemoveVIP(ctx, t.GroupID, t.UserID); err != nil {
		w.log.Warn("vip_expire: RemoveVIP failed", logger.Error(err), logger.Int64("group_id", t.GroupID), logger.Int64("user_id", t.UserID))
		w.logActionEnd(req, "retry", err)
		return err
	}
	// NOTE boundary: the task payload carries no grant generation, so a
	// renewed VIP grant can still be removed by an older timer; fixing
	// that needs a task-contract change outside this core.
	entry := w.auditEntryFor(ctx, req, 0, "succeeded", "ok", map[string]any{"scheduled": true})
	entry.Action = "vip_expire"
	if err := w.writeAudit(ctx, entry); err != nil {
		w.logActionEnd(req, "retry", err)
		return err
	}
	w.logActionEnd(req, "succeeded", nil)
	return nil
}
