package actionworker

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// logChannelRelevant is plan 008 §8.6's list as amended by fix-COURT.md
// category 3: every punitive action — delete, purge and join-request
// decline included — reaches the group's log channel when one is
// configured, because "deleted/banned and no news came" is the owner's
// complaint this cycle closes. Send/edit/pin traffic stays out.
func logChannelRelevant(action models.ActionType) bool {
	switch action {
	case models.ActionBan, models.ActionUnban, models.ActionKick,
		models.ActionMute, models.ActionUnlock,
		models.ActionWarn, models.ActionGlobalBan,
		models.ActionPromote, models.ActionDemote,
		models.ActionLockGroup, models.ActionReopenGroup,
		models.ActionDelete, models.ActionPurge,
		models.ActionDeclineJoinRequest:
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
// forwardToLogChannel reports whether the entry actually reached the log
// channel. It is always in addition to the visible group/user notice
// (notifyDefault), never instead of it. A named service delete is not
// mirrored (it is cleanup, not moderation); its audit row still is.
//
// logChannelSnapshotHook is a test seam for the settings read (the store
// is concrete); production leaves it nil.
var logChannelSnapshotHook func(ctx context.Context, groupID int64) (*groupsettings.Snapshot, error)

func (w *Worker) logChannelSnapshot(ctx context.Context, groupID int64) (*groupsettings.Snapshot, error) {
	if logChannelSnapshotHook != nil {
		return logChannelSnapshotHook(ctx, groupID)
	}
	if w.settings == nil {
		return nil, errAuditUnavailable
	}
	return w.settings.Get(ctx, groupID)
}
func (w *Worker) forwardToLogChannel(ctx context.Context, req models.ActionRequest, botID int64, outcome string) bool {
	if !logChannelRelevant(req.Action) {
		return false
	}
	if req.Action == models.ActionDelete && !isPunitiveRequest(req) {
		return false // named service cleanup: audit only, no log-channel mirror
	}
	snap, err := w.logChannelSnapshot(ctx, req.GroupID)
	if err != nil || snap.Settings.LogChannelID == 0 {
		return false
	}

	w.botsMu.RLock()
	client := w.bots[botID]
	w.botsMu.RUnlock()
	if client == nil {
		client = w.anyBotClient()
	}
	if client == nil {
		return false
	}

	lang := locale.Lang(snap.Settings.Language)
	actionLabel := string(req.Action)
	if outcome != "" && outcome != "succeeded" && outcome != "already_applied" {
		actionLabel += " (" + outcome + ")"
	}
	target := req.PunitiveTargetID()
	text := locale.T(lang, "log.entry", actionLabel, req.GroupID, locale.Mention(target, ""), req.Reason)
	if req.Producer != "" || req.DecisionID != "" {
		text += "\nProducer: " + req.Producer + " Decision: " + req.DecisionID
	}
	if err := client.sendMessage(ctx, snap.Settings.LogChannelID, text); err != nil {
		w.log.Warn("log channel: send failed",
			logger.Error(err),
			logger.Int64("group_id", req.GroupID),
			logger.Int64("log_channel_id", snap.Settings.LogChannelID),
		)
		return false
	}
	return true
}
