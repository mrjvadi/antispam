package actionworker

import (
	"context"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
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

// selfInflictedRestrictTTL only needs to outlast the round trip of our own
// restrictChatMember call plus Telegram delivering the resulting
// chat_member update back through the gateway to dispatcher — a few
// seconds is generous margin, not a window meant to matter for any later,
// unrelated event on the same user.
const selfInflictedRestrictTTL = 15 * time.Second

// markSelfInflictedRestrict tells dispatcher's routeChatMember that the
// left/kicked→restricted chat_member transition about to arrive for
// (groupID, userID) was caused by this mute call, not an organic Telegram
// join — see shared/redisstore.MarkSelfInflictedRestrict's doc comment for
// the full disambiguation story (found 2026-08-28: muting a user Telegram
// currently considers not-a-member, e.g. banned earlier then unbanned but
// not yet rejoined, was misclassified as a fresh join and fired the
// group's welcome message). Best-effort and non-fatal, same as
// recordMuteTracking: a write failure must never block the mute itself.
func (w *Worker) markSelfInflictedRestrict(ctx context.Context, groupID, userID int64) {
	if w.store == nil {
		return
	}
	if err := w.store.MarkSelfInflictedRestrict(ctx, groupID, userID, selfInflictedRestrictTTL); err != nil {
		w.log.Warn("mark self-inflicted restrict failed", logger.Error(err), logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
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
func (w *Worker) sendWarnMessage(ctx context.Context, client *telegramClient, req models.ActionRequest, text string) error {
	fingerprint, duplicate := w.claimBotMessage(ctx, req, text)
	if duplicate {
		return nil
	}

	chatID := req.GroupID
	msgID, err := client.sendMessageResult(ctx, chatID, text)
	if err != nil {
		w.releaseBotMessageClaim(ctx, fingerprint)
		return err
	}
	if msgID == 0 {
		w.releaseBotMessageClaim(ctx, fingerprint)
		return errSendReturnedNoMessageID("sendMessage")
	}
	autoDeleteSecs := w.deleteAfterSeconds(ctx, req)
	if autoDeleteSecs <= 0 {
		return nil
	}
	w.scheduleMessageDelete(ctx, client, chatID, msgID, autoDeleteSecs)
	return nil
}

// scheduleMessageDelete uses the durable scheduler when available and keeps a
// nil-scheduler fallback for unit tests/dev. A stable task dedup key prevents
// ACK redelivery from creating several delete jobs for the same Telegram
// message.
func (w *Worker) scheduleMessageDelete(ctx context.Context, client *telegramClient, chatID, msgID int64, afterSeconds int) error {
	runAt := time.Now().Add(time.Duration(afterSeconds) * time.Second)
	if w.scheduler == nil {
		// No durable scheduler wired (e.g. tests) — fall back to the
		// original in-process timer rather than silently dropping the
		// auto-delete.
		go func() {
			time.Sleep(time.Duration(afterSeconds) * time.Second)
			if err := client.deleteMessage(context.Background(), chatID, msgID); err != nil && ClassifyTelegramError(err) != ErrClassAlreadyApplied {
				w.log.Warn("auto-delete failed", logger.Error(err),
					logger.String("producer", "service:delete-message"),
					logger.Int64("group_id", chatID), logger.Int64("message_id", msgID))
			}
		}()
		return nil
	}

	task := deleteMessageTask{BotID: client.botID(), ChatID: chatID, MessageID: msgID}
	if err := w.scheduler.Schedule(ctx, taskTypeDeleteMessage, task, runAt,
		scheduler.WithDedupKey(fmt.Sprintf("delete_message:%d:%d", chatID, msgID))); err != nil {
		w.log.Warn("schedule auto-delete failed", logger.Error(err))
		// The message was already sent. Preserve the cleanup contract even if
		// durable storage is temporarily unavailable; the fallback is lost on
		// process restart, but is preferable to silently keeping the message.
		go func() {
			time.Sleep(time.Duration(afterSeconds) * time.Second)
			if deleteErr := client.deleteMessage(context.Background(), chatID, msgID); deleteErr != nil && ClassifyTelegramError(deleteErr) != ErrClassAlreadyApplied {
				w.log.Warn("auto-delete fallback failed", logger.Error(deleteErr),
					logger.String("producer", "service:delete-message"),
					logger.Int64("group_id", chatID), logger.Int64("message_id", msgID))
			}
		}()
	}
	return nil
}

func (w *Worker) deleteAfterSeconds(ctx context.Context, req models.ActionRequest) int {
	if req.DeleteAfterSeconds > 0 {
		return req.DeleteAfterSeconds
	}
	policy := w.resolveMessageLifetimePolicy(ctx, req.GroupID)
	lifetime, err := groupsettings.ToTelegramUILifetime(policy)
	if err != nil || lifetime.Permanent || lifetime.AfterSeconds <= 0 {
		return 0
	}
	return int(lifetime.AfterSeconds)
}
