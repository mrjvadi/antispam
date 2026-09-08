package actionworker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
)

// handleDeleteMessageTask is the durable-scheduler handler for
// taskTypeDeleteMessage — replaces the in-process auto-delete timer so a
// worker restart doesn't lose a pending deletion.
func (w *Worker) handleDeleteMessageTask(ctx context.Context, payload []byte) error {
	var t deleteMessageTask
	if err := json.Unmarshal(payload, &t); err != nil {
		return fmt.Errorf("unmarshal delete_message task: %w", err)
	}
	w.botsMu.RLock()
	client, ok := w.bots[t.BotID]
	w.botsMu.RUnlock()
	if !ok {
		return fmt.Errorf("bot %d not available on this worker", t.BotID)
	}
	err := client.deleteMessage(ctx, t.ChatID, t.MessageID)
	if err == nil {
		return nil
	}
	// Same finding, same fix as handlePanelTimeoutTask just below (see its
	// own doc comment for the original 2026-08-09 incident): whoever this
	// task's target message belongs to may well have already deleted it
	// themselves before the delayed cleanup fired — an admin manually
	// clearing their own command message before command_cleanup_secs
	// elapses is completely ordinary, not an error condition. Live-found
	// 2026-09-05 testing /تنظیمات: every one of this session's own manual
	// clean-up deletes (required so test content doesn't linger visibly
	// in the group) races this exact scheduled task, and — unlike
	// panel_timeout — it used to return the raw "message to delete not
	// found" straight through, so the scheduler retried it with backoff
	// and eventually dead-lettered it for a state that was already
	// correct. taskTypeDeleteMessage backs 3 real call sites
	// (mutetracking.go, scheduledposts.go, and the command-cleanup delay
	// referenced above), all sharing this same benign race.
	if ClassifyTelegramError(err) == ErrClassAlreadyApplied {
		return nil
	}
	return err
}

// handleReopenGroupTask is the durable-scheduler handler for
// taskTypeReopenGroup — replaces sybil-detection's in-process raid
// auto-reopen timer. Runs the reopen through the same candidate-bot
// selection every other action uses, since the bot that locked the group
// may no longer be the best (or only) eligible one by the time it reopens.
func (w *Worker) handleReopenGroupTask(ctx context.Context, payload []byte) error {
	var t reopenGroupTask
	if err := json.Unmarshal(payload, &t); err != nil {
		return fmt.Errorf("unmarshal reopen_group task: %w", err)
	}
	req := models.ActionRequest{GroupID: t.ChatID, Action: models.ActionReopenGroup, Reason: t.Reason}

	candidates, err := w.candidateBotsFor(ctx, req)
	if err != nil {
		return err
	}
	var lastErr error
	for _, botID := range candidates {
		w.botsMu.RLock()
		client, ok := w.bots[botID]
		w.botsMu.RUnlock()
		if !ok {
			continue
		}
		if err := w.execute(ctx, client, req, nil); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no candidate bot available")
	}
	return fmt.Errorf("reopen group %d: %w", t.ChatID, lastErr)
}

// handleCaptchaTimeoutTask is the durable-scheduler handler for
// models.TaskTypeCaptchaTimeout (phase 3H) — kicks a new member who never
// verified their captcha in time. Checks IsCaptchaPending first: a user
// who verified before the timer fired already had ClearCaptchaPending
// called, so this is a no-op for them rather than a wrongful kick. "Kick"
// here is the standard Telegram ban-then-immediate-unban trick (there is
// no distinct kick primitive) so the user can rejoin and try again, unlike
// a real ban.
func (w *Worker) handleCaptchaTimeoutTask(ctx context.Context, payload []byte) error {
	var t models.CaptchaTimeoutTask
	if err := json.Unmarshal(payload, &t); err != nil {
		return fmt.Errorf("unmarshal captcha_timeout task: %w", err)
	}

	if w.store == nil {
		return nil
	}
	pending, err := w.store.IsCaptchaPending(ctx, t.GroupID, t.UserID)
	if err != nil || !pending {
		return nil
	}
	if err := w.store.ClearCaptchaPending(ctx, t.GroupID, t.UserID); err != nil {
		w.log.Warn("captcha_timeout: ClearCaptchaPending failed", logger.Error(err), logger.Int64("group_id", t.GroupID), logger.Int64("user_id", t.UserID))
	}

	req := models.ActionRequest{GroupID: t.GroupID, UserID: t.UserID, Action: models.ActionBan}
	candidates, err := w.candidateBotsFor(ctx, req)
	if err != nil {
		return err
	}
	var lastErr error
	for _, botID := range candidates {
		w.botsMu.RLock()
		client, ok := w.bots[botID]
		w.botsMu.RUnlock()
		if !ok {
			continue
		}
		if err := client.banUser(ctx, t.GroupID, t.UserID, 0, true); err == nil {
			_ = client.unbanUser(ctx, t.GroupID, t.UserID)
			w.emitBehaviorSignalDirect(ctx, t.UserID, t.GroupID, models.SignalCaptchaFailed)
			return nil
		} else {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no candidate bot available")
	}
	return fmt.Errorf("captcha timeout kick group=%d user=%d: %w", t.GroupID, t.UserID, lastErr)
}

// handleJoinRequestTimeoutTask is the durable-scheduler handler for
// models.TaskTypeJoinRequestTimeout (plan 008 §9.3) — declines a
// chat_join_request whose captcha was never answered in time. Mirrors
// handleCaptchaTimeoutTask's own IsCaptchaPending guard exactly: a request
// already approved by verifyCaptcha already cleared the pending flag, so
// this becomes a no-op instead of wrongly declining an admitted user.
func (w *Worker) handleJoinRequestTimeoutTask(ctx context.Context, payload []byte) error {
	var t models.JoinRequestTimeoutTask
	if err := json.Unmarshal(payload, &t); err != nil {
		return fmt.Errorf("unmarshal join_request_timeout task: %w", err)
	}

	if w.store == nil {
		return nil
	}
	pending, err := w.store.IsJoinRequestPending(ctx, t.GroupID, t.UserID)
	if err != nil || !pending {
		return nil
	}
	if err := w.store.ClearJoinRequestPending(ctx, t.GroupID, t.UserID); err != nil {
		w.log.Warn("join_request_timeout: ClearJoinRequestPending failed", logger.Error(err), logger.Int64("group_id", t.GroupID), logger.Int64("user_id", t.UserID))
	}

	req := models.ActionRequest{GroupID: t.GroupID, UserID: t.UserID, Action: models.ActionDeclineJoinRequest}
	candidates, err := w.candidateBotsFor(ctx, req)
	if err != nil {
		return err
	}
	var lastErr error
	for _, botID := range candidates {
		w.botsMu.RLock()
		client, ok := w.bots[botID]
		w.botsMu.RUnlock()
		if !ok {
			continue
		}
		if err := client.declineJoinRequest(ctx, t.GroupID, t.UserID); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no candidate bot available")
	}
	return fmt.Errorf("join request timeout decline group=%d user=%d: %w", t.GroupID, t.UserID, lastErr)
}

// handleEmergencyExpireTask is the durable-scheduler handler for
// models.TaskTypeEmergencyExpire (plan 008 §9.4). Deactivation itself is
// Redis-TTL-driven, not this task — EmergencyStatus is checked first so a
// group already cleared early via /noattack doesn't get a stale "ended"
// notification here on top of /noattack's own immediate one.
func (w *Worker) handleEmergencyExpireTask(ctx context.Context, payload []byte) error {
	var t models.EmergencyExpireTask
	if err := json.Unmarshal(payload, &t); err != nil {
		return fmt.Errorf("unmarshal emergency_expire task: %w", err)
	}

	if w.store == nil {
		return nil
	}
	active, _, err := w.store.EmergencyStatus(ctx, t.GroupID)
	if err != nil || !active {
		return nil
	}
	if err := w.store.ClearEmergencyActive(ctx, t.GroupID); err != nil {
		// Genuinely more consequential than the other Clear* cases: a
		// failure here leaves EmergencyStatus reporting "active" past its
		// intended expiry, so applyEmergencyJoinPolicy keeps muting/kicking
		// new joins indefinitely instead of returning to normal — logged
		// at Warn, not left invisible (2026-08-10 audit fix).
		w.log.Warn("emergency_expire: ClearEmergencyActive failed", logger.Error(err), logger.Int64("group_id", t.GroupID))
	}
	if t.Text == "" {
		return nil
	}

	req := models.ActionRequest{GroupID: t.GroupID, Action: models.ActionSendMessage, Reason: t.Text}
	candidates, err := w.candidateBotsFor(ctx, req)
	if err != nil {
		return nil // best-effort notification only — never fail the task over it
	}
	for _, botID := range candidates {
		w.botsMu.RLock()
		client, ok := w.bots[botID]
		w.botsMu.RUnlock()
		if !ok {
			continue
		}
		_ = client.sendMessage(ctx, t.GroupID, t.Text)
		break
	}
	return nil
}

// startPanelIdleLifecycle begins the sliding idle clock as soon as Telegram
// returns the initial panel message id. This closes the old gap where a panel
// that was opened and never clicked had no timeout at all.
func (w *Worker) startPanelIdleLifecycle(ctx context.Context, client *telegramClient, chatID, messageID int64) {
	idle := time.Duration(models.DefaultPanelIdleSeconds) * time.Second
	if w.store != nil {
		if err := w.store.SetPanelActive(ctx, chatID, messageID, idle); err != nil {
			w.log.Warn("panel: failed to start activity flag", logger.Error(err), logger.Int64("chat_id", chatID), logger.Int64("message_id", messageID))
		}
	}
	if w.scheduler == nil {
		return
	}
	task := models.PanelTimeoutTask{ChatID: chatID, MessageID: messageID, BotID: client.botID()}
	if err := w.scheduler.Schedule(ctx, models.TaskTypePanelTimeout, task, time.Now().Add(idle)); err != nil {
		w.log.Warn("panel: failed to schedule initial idle timeout", logger.Error(err), logger.Int64("chat_id", chatID), logger.Int64("message_id", messageID))
	}
}

// handlePanelTimeoutTask is the durable-scheduler handler for
// models.TaskTypePanelTimeout — deletes an open /panel/pv/superpanel
// message nobody has touched during DefaultPanelIdleSeconds. IsPanelActive
// is the staleness check: command-handler refreshes
// this flag on every button press, so if it's still set, a later press
// already covers the real timeout and this particular task is stale —
// no-op rather than closing a panel that's actively being used. Clears
// the flag itself on the way out so a redelivered/duplicate copy of this
// same task doesn't re-delete an already-closed message.
func (w *Worker) handlePanelTimeoutTask(ctx context.Context, payload []byte) error {
	var t models.PanelTimeoutTask
	if err := json.Unmarshal(payload, &t); err != nil {
		return fmt.Errorf("unmarshal panel_timeout task: %w", err)
	}

	if w.store == nil {
		return nil
	}
	active, err := w.store.IsPanelActive(ctx, t.ChatID, t.MessageID)
	if err != nil {
		return err
	}
	if active {
		return nil
	}
	if err := w.store.ClearPanelActive(ctx, t.ChatID, t.MessageID); err != nil {
		// Self-healing (the flag's own TTL eventually expires it), logged
		// only for visibility (2026-08-10 audit fix) — same class of Redis
		// coordination-state discard as the join-gate ones fixed alongside it.
		w.log.Warn("panel_timeout: ClearPanelActive failed", logger.Error(err), logger.Int64("chat_id", t.ChatID), logger.Int64("message_id", t.MessageID))
	}

	w.botsMu.RLock()
	client, ok := w.bots[t.BotID]
	w.botsMu.RUnlock()
	if !ok {
		return nil // bot no longer configured — nothing to delete through
	}

	err = client.deleteMessage(ctx, t.ChatID, t.MessageID)
	if err == nil {
		return nil
	}
	// Live-test finding: pressing the panel's own "بستن" (Close) button
	// deletes the message and clears the activity flag (publishPanelClose),
	// but any panel_timeout task scheduled by an earlier button press
	// during that same session is still sitting in the scheduler — it
	// fires later, sees IsPanelActive == false (correctly, since Close
	// cleared it), and lands right here trying to delete an already-deleted
	// message. "message to delete not found" is exactly
	// ClassifyTelegramError's ErrClassAlreadyApplied case (same
	// classifier execute()'s own candidate-bot loop already applies to
	// every other action) — the desired end state (panel closed) is
	// already true, so this must be treated as success, not retried until
	// it exhausts MaxDeliver and lands in the DLQ (previously: 100% of
	// panel_timeout tasks whose panel had already been explicitly closed
	// ended up there, live-verified against the running system).
	if ClassifyTelegramError(err) == ErrClassAlreadyApplied {
		return nil
	}
	return err
}

// handleRevertSettingTask is the durable-scheduler handler for
// taskTypeRevertSetting (prog.md §47) — restores a group's settings to
// their pre-temporary-change state. No Telegram call involved; a crashed
// worker just means another replica claims the due row later, same as
// every other scheduled task.
func (w *Worker) handleRevertSettingTask(ctx context.Context, payload []byte) error {
	var t revertSettingTask
	if err := json.Unmarshal(payload, &t); err != nil {
		return fmt.Errorf("unmarshal revert_setting task: %w", err)
	}
	_, err := w.settings.UpdateSettings(ctx, t.GroupID, func(s *groupsettings.Settings) {
		*s = t.Previous
	})
	return err
}

// ScheduleSettingRevert schedules a group's settings to be restored to
// previous at runAt — exported so any producer (e.g. a future timed-lock
// command) can create a temporary settings change without needing its own
// scheduler.Store wiring; this worker already owns the durable scheduler.
func ScheduleSettingRevert(ctx context.Context, sched *scheduler.Store, groupID int64, previous groupsettings.Settings, runAt time.Time) error {
	return sched.Schedule(ctx, taskTypeRevertSetting, revertSettingTask{GroupID: groupID, Previous: previous}, runAt)
}
