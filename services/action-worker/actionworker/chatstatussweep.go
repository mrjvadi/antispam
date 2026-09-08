package actionworker

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/botregistry"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
)

// chatstatussweep.go is plan 050's ChatFullInfo group-status sweep (Plan 017
// Phase B, sub-step 2 — the half plan 037 deliberately deferred, see that
// plan's Scope boundaries). Structurally a near-exact mirror of
// adminreconcile.go's admin-drift sweep: one group per tick, paced (not a
// fan-out), self-rescheduling, disabled by default. The two sweeps stay
// separate task types/handlers rather than merged into one, matching this
// codebase's existing precedent of one sweep per concern (mirrors
// handleNightModeCheckTask/handleRetentionTask each owning their own single
// concern too) — a future need to poll at different cadences or independently
// disable one without the other would otherwise be blocked by a merge.

// taskTypeChatStatusSweep is local to this package, same reasoning as
// taskTypeAdminReconcile: both scheduling and handling happen entirely
// within action-worker.
const taskTypeChatStatusSweep = "chat_status_sweep"

// chatStatusSweepDedupKey is fixed, not per-instance — same singleton-task
// idiom as adminReconcileDedupKey, so at most one sweep is ever pending
// regardless of how many action-worker replicas run.
const chatStatusSweepDedupKey = "chat_status_sweep:singleton"

// chatStatusSweepCursorKey names this sweep's round-robin position in Redis
// (redisstore.Store.GetAndAdvanceCursor) — distinct from
// adminReconcileCursorKey so the two sweeps never share a rotation
// position, matching the two independent in-process fields this replaces.
const chatStatusSweepCursorKey = "chat_status_sweep"

// handleChatStatusSweepTask processes exactly one group per tick, calling
// getChatFullInfo and writing the 5-field group-status snapshot into
// groupsettings.Settings.ChatStatus. Every failure path (no groups, no
// candidate bot, Telegram error, settings write error) is logged and
// skipped, never lets the sweep die — matching handleAdminReconcileTask's
// own "always keep going, only reschedule failure is worth surfacing"
// discipline exactly.
func (w *Worker) handleChatStatusSweepTask(ctx context.Context, _ []byte) error {
	defer func() {
		if err := w.scheduler.Schedule(ctx, taskTypeChatStatusSweep, nil, time.Now().Add(w.chatStatusSweepInterval), scheduler.WithDedupKey(chatStatusSweepDedupKey)); err != nil {
			w.log.Warn("failed to reschedule chat status sweep", logger.Error(err))
		}
	}()

	groupIDs, err := w.pg.GetAllGroupIDs(ctx)
	if err != nil {
		w.log.Warn("chat status sweep: GetAllGroupIDs failed", logger.Error(err))
		return nil
	}
	if len(groupIDs) == 0 {
		return nil
	}

	// The rotation position lives in Redis, not an in-process field — see
	// worker.go's own doc comment on why (uneven fleet-wide coverage under
	// horizontal scaling otherwise). A Redis failure here fails this tick
	// closed (skip, log, try again next tick) rather than falling back to
	// any in-process counter, which would silently reintroduce that exact
	// bug.
	if w.store == nil {
		w.log.Warn("chat status sweep: no redis store wired — skipping tick")
		return nil
	}
	cursor, err := w.store.GetAndAdvanceCursor(ctx, chatStatusSweepCursorKey, len(groupIDs))
	if err != nil {
		w.log.Warn("chat status sweep: cursor advance failed — skipping tick", logger.Error(err))
		return nil
	}
	groupID := groupIDs[cursor]

	candidates, err := w.registry.CandidateActionBots(ctx, groupID, botregistry.CapNone)
	if err != nil || len(candidates) == 0 {
		w.log.Warn("chat status sweep: no candidate bot", logger.Int64("group_id", groupID), logger.Error(err))
		return nil
	}

	w.botsMu.RLock()
	var client *telegramClient
	for _, botID := range candidates {
		if c, ok := w.bots[botID]; ok {
			client = c
			break
		}
	}
	w.botsMu.RUnlock()
	if client == nil {
		w.log.Warn("chat status sweep: candidate bot not in local client map", logger.Int64("group_id", groupID))
		return nil
	}

	info, err := client.getChatFullInfo(ctx, groupID)
	if err != nil {
		w.log.Warn("chat status sweep: getChatFullInfo failed", logger.Int64("group_id", groupID), logger.Error(err))
		return nil
	}

	if _, err := w.settings.UpdateSettings(ctx, groupID, func(s *groupsettings.Settings) {
		s.ChatStatus = &groupsettings.ChatStatus{
			JoinByRequest:                info.JoinByRequest,
			HasVisibleHistory:            info.HasVisibleHistory,
			SlowModeDelay:                info.SlowModeDelay,
			HasAggressiveAntiSpamEnabled: info.HasAggressiveAntiSpamEnabled,
			UnrestrictBoostCount:         info.UnrestrictBoostCount,
			Permissions:                  info.Permissions,
			UpdatedAt:                    time.Now().Unix(),
		}
	}); err != nil {
		w.log.Warn("chat status sweep: UpdateSettings failed", logger.Int64("group_id", groupID), logger.Error(err))
		return nil
	}

	w.log.Debug("chat status sweep: snapshot refreshed", logger.Int64("group_id", groupID))
	return nil
}
