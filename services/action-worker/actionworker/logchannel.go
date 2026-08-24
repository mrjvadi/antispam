package actionworker

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// logChannelRelevant is plan 008 §8.6's list, restricted to what
// action-worker itself executes — settings changes and invite-link flag/
// revoke are logged directly from command-handler instead (see
// cmdhandler's forwardToLogChannel), since those never produce an
// ActionRequest at all. Deliberately excludes high-volume, low-signal
// actions (Delete, Purge, SendMessage, EditMessage, AnswerCallback, Pin/
// Unpin) — a log channel that mirrors every deleted message would be
// noise, not a moderation log.
func logChannelRelevant(action models.ActionType) bool {
	switch action {
	case models.ActionBan, models.ActionUnban, models.ActionKick,
		models.ActionMute, models.ActionUnlock,
		models.ActionWarn, models.ActionGlobalBan,
		models.ActionPromote, models.ActionDemote,
		models.ActionLockGroup, models.ActionReopenGroup:
		return true
	default:
		return false
	}
}

// forwardToLogChannel mirrors one action-worker-executed action into the
// group's configured log channel (plan 008 §8.6) — a notification
// projection, never the source of truth (that's PostgreSQL's audit_log,
// already written by finish() before this is ever called). Best-effort:
// any failure here (no channel configured, bot not a member of it, send
// error) is logged and swallowed, never propagated back to fail or retry
// the moderation action that already succeeded.
func (w *Worker) forwardToLogChannel(ctx context.Context, req models.ActionRequest, botID int64) {
	if !logChannelRelevant(req.Action) || w.settings == nil {
		return
	}
	snap, err := w.settings.Get(ctx, req.GroupID)
	if err != nil || snap.Settings.LogChannelID == 0 {
		return
	}

	w.botsMu.RLock()
	client := w.bots[botID]
	w.botsMu.RUnlock()
	if client == nil {
		return
	}

	lang := locale.Lang(snap.Settings.Language)
	text := locale.T(lang, "log.entry", string(req.Action), req.GroupID, locale.Mention(req.UserID, ""), req.Reason)
	if err := client.sendMessage(ctx, snap.Settings.LogChannelID, text); err != nil {
		w.log.Warn("log channel: send failed",
			logger.Error(err),
			logger.Int64("group_id", req.GroupID),
			logger.Int64("log_channel_id", snap.Settings.LogChannelID),
		)
	}
}
