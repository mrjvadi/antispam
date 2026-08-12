package actionworker

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// recordMuteTracking/clearMuteTracking back /mutelist (plan 008 §8.3) —
// Telegram has no "list restricted members" call, so action-worker mirrors
// every successful mute/unmute/ban/kick into active_mutes itself. Best-
// effort and non-fatal: a tracking-write failure must never undo or fail
// the Telegram action that already succeeded, only degrade /mutelist's
// accuracy until the next successful write.
func (w *Worker) recordMuteTracking(ctx context.Context, req models.ActionRequest) {
	if w.pg == nil {
		return
	}
	var expiresAt *time.Time
	if req.Duration > 0 {
		t := time.Now().Add(time.Duration(req.Duration) * time.Second)
		expiresAt = &t
	}
	if err := w.pg.RecordMute(ctx, req.GroupID, req.UserID, 0, req.Reason, expiresAt); err != nil {
		w.log.Warn("mute tracking: record failed", logger.Error(err), logger.Int64("group_id", req.GroupID), logger.Int64("user_id", req.UserID))
	}
}

// resolveBanRevokeMessages reads the per-group ban policy (plan 018
// §Phase A — "revoke_messages per-policy به‌جای هاردکد"). Best-effort: a
// missing settings store, a fetch failure, or an unset override all fall
// back to true, matching this codebase's actual behavior before this
// field existed — a settings lookup problem must never block a ban from
// executing, and it must never silently change what today's groups get
// either.
func (w *Worker) resolveBanRevokeMessages(ctx context.Context, groupID int64) bool {
	if w.settings == nil {
		return true
	}
	snap, err := w.settings.Get(ctx, groupID)
	if err != nil || snap.Settings.BanRevokeMessages == nil {
		return true
	}
	return *snap.Settings.BanRevokeMessages
}

func (w *Worker) clearMuteTracking(ctx context.Context, groupID, userID int64) {
	if w.pg == nil {
		return
	}
	if err := w.pg.ClearMute(ctx, groupID, userID); err != nil {
		w.log.Warn("mute tracking: clear failed", logger.Error(err), logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
	}
}

// sendWarnMessage sends a text reply and, if the group's effective
// auto-delete duration is set, schedules deletion of that specific message
// after the configured delay — keeps groups tidy the same way DigiAnti's
// auto-cleanup does.
func (w *Worker) sendWarnMessage(ctx context.Context, client *telegramClient, chatID int64, text string) error {
	autoDeleteSecs := w.resolveAutoDeleteSecs(ctx, chatID)
	if autoDeleteSecs <= 0 {
		return client.sendMessage(ctx, chatID, text)
	}

	msgID, err := client.sendMessageResult(ctx, chatID, text)
	if err != nil {
		return err
	}
	if msgID == 0 {
		return nil
	}

	runAt := time.Now().Add(time.Duration(autoDeleteSecs) * time.Second)
	if w.scheduler == nil {
		// No durable scheduler wired (e.g. tests) — fall back to the
		// original in-process timer rather than silently dropping the
		// auto-delete.
		go func() {
			time.Sleep(time.Duration(autoDeleteSecs) * time.Second)
			if err := client.deleteMessage(context.Background(), chatID, msgID); err != nil {
				w.log.Warn("auto-delete failed", logger.Error(err))
			}
		}()
		return nil
	}

	task := deleteMessageTask{BotID: client.botID(), ChatID: chatID, MessageID: msgID}
	if err := w.scheduler.Schedule(ctx, taskTypeDeleteMessage, task, runAt); err != nil {
		w.log.Warn("schedule auto-delete failed", logger.Error(err))
	}
	return nil
}

// resolveAutoDeleteSecs returns the group's per-group auto-delete duration
// when set, falling back to the system default (AUTO_DELETE_SECS) when the
// group has no override or the settings lookup is unavailable/fails —
// Mongo/Redis issues must never block sending the warn message.
func (w *Worker) resolveAutoDeleteSecs(ctx context.Context, groupID int64) int {
	if w.settings == nil {
		return w.autoDeleteSecs
	}
	snap, err := w.settings.Get(ctx, groupID)
	if err != nil {
		w.log.Warn("groupsettings: get failed — using system default auto-delete", logger.Int64("group_id", groupID), logger.Error(err))
		return w.autoDeleteSecs
	}
	if snap.Settings.AutoDeleteSecs != nil {
		return *snap.Settings.AutoDeleteSecs
	}
	return w.autoDeleteSecs
}
