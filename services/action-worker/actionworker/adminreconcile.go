package actionworker

import (
	"context"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/botregistry"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
)

// taskTypeAdminReconcile is plan 037's periodic admin-drift sweep (Plan 017
// Phase B). Local to this package (not shared/models) — both scheduling
// and handling happen entirely within action-worker, the only service that
// runs the durable scheduler (Start's own comment: "this worker holds the
// Telegram clients every registered handler needs").
const taskTypeAdminReconcile = "admin_reconcile_sweep"

// adminReconcileDedupKey is fixed, not per-instance — mirrors
// shared/scheduler/retention.go's own singleton-task idiom, so at most one
// sweep is ever pending regardless of how many action-worker replicas run.
const adminReconcileDedupKey = "admin_reconcile_sweep:singleton"

// adminReconcileCursorKey names this sweep's round-robin position in Redis
// (redisstore.Store.GetAndAdvanceCursor) — distinct from
// chatStatusSweepCursorKey so the two sweeps never share a rotation
// position, matching the two independent in-process fields this replaces.
const adminReconcileCursorKey = "admin_reconcile_sweep"

// permissionsForReconciledAdmin mirrors events-manager's own
// permissionsForPromotion (plan 074's fix) — a creator gets every bit
// this project defines, a regular administrator gets exactly what
// getChatAdministrators reported for their real Telegram rights. Zero
// value (found == false, e.g. a defensive lookup miss) degrades to no
// permissions at all rather than a guess, matching this whole sweep's
// existing "always keep going, never guess" discipline.
func permissionsForReconciledAdmin(a telegramChatAdmin) int {
	if a.Status == "creator" {
		return groupsettings.FullPermissions
	}
	return groupsettings.PermissionsFromTelegramRights(groupsettings.TelegramAdminRights{
		CanDeleteMessages:  a.CanDeleteMessages,
		CanRestrictMembers: a.CanRestrictMembers,
		CanPromoteMembers:  a.CanPromoteMembers,
		CanChangeInfo:      a.CanChangeInfo,
		CanPinMessages:     a.CanPinMessages,
		CanManageChat:      a.CanManageChat,
	})
}

// handleAdminReconcileTask processes exactly one group per tick (paced,
// not a fan-out over every group at once — see plan 037's rate-limit
// reasoning), then reschedules itself. Every failure path (no groups, no
// candidate bot, Telegram error) is logged and skipped, never lets the
// sweep die — only a failure to reschedule itself is worth surfacing, and
// even that is just logged (matching handleNightModeCheckTask/
// handleRetentionTask's own "always keep going" discipline).
func (w *Worker) handleAdminReconcileTask(ctx context.Context, _ []byte) error {
	defer func() {
		if err := w.scheduler.Schedule(ctx, taskTypeAdminReconcile, nil, time.Now().Add(w.adminReconcileInterval), scheduler.WithDedupKey(adminReconcileDedupKey)); err != nil {
			w.log.Warn("failed to reschedule admin reconcile sweep", logger.Error(err))
		}
	}()

	groupIDs, err := w.pg.GetAllGroupIDs(ctx)
	if err != nil {
		w.log.Warn("admin reconcile: GetAllGroupIDs failed", logger.Error(err))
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
		w.log.Warn("admin reconcile: no redis store wired — skipping tick")
		return nil
	}
	cursor, err := w.store.GetAndAdvanceCursor(ctx, adminReconcileCursorKey, len(groupIDs))
	if err != nil {
		w.log.Warn("admin reconcile: cursor advance failed — skipping tick", logger.Error(err))
		return nil
	}
	groupID := groupIDs[cursor]

	candidates, err := w.registry.CandidateActionBots(ctx, groupID, botregistry.CapNone)
	if err != nil || len(candidates) == 0 {
		w.log.Warn("admin reconcile: no candidate bot", logger.Int64("group_id", groupID), logger.Error(err))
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
		w.log.Warn("admin reconcile: candidate bot not in local client map", logger.Int64("group_id", groupID))
		return nil
	}

	telegramAdmins, err := client.getChatAdministrators(ctx, groupID)
	if err != nil {
		w.log.Warn("admin reconcile: getChatAdministrators failed", logger.Int64("group_id", groupID), logger.Error(err))
		return nil
	}

	snap, err := w.settings.Get(ctx, groupID)
	if err != nil {
		w.log.Warn("admin reconcile: settings.Get failed", logger.Int64("group_id", groupID), logger.Error(err))
		return nil
	}

	humanTelegramAdminIDs := make([]int64, 0, len(telegramAdmins))
	// byUserID backs each toAdd entry's real permission derivation below —
	// diffAdmins itself works on plain IDs (see its own doc comment on why),
	// so the full telegramChatAdmin (status + rights) each ID came from
	// would otherwise be lost by the time toAdd is available.
	byUserID := make(map[int64]telegramChatAdmin, len(telegramAdmins))
	for _, a := range telegramAdmins {
		if !a.IsBot {
			humanTelegramAdminIDs = append(humanTelegramAdminIDs, a.UserID)
			byUserID[a.UserID] = a
		}
	}

	toAdd, toRemove := diffAdmins(humanTelegramAdminIDs, snap.Admins)
	for _, userID := range toAdd {
		if _, err := w.settings.AddAdmin(ctx, groupID, groupsettings.Admin{
			UserID:      userID,
			Permissions: permissionsForReconciledAdmin(byUserID[userID]),
			Source:      "admin_reconcile",
		}); err != nil {
			w.log.Warn("admin reconcile: AddAdmin failed", logger.Int64("group_id", groupID), logger.Int64("user_id", userID), logger.Error(err))
		}
	}
	for _, userID := range toRemove {
		if _, err := w.settings.RemoveAdmin(ctx, groupID, userID); err != nil {
			w.log.Warn("admin reconcile: RemoveAdmin failed", logger.Int64("group_id", groupID), logger.Int64("user_id", userID), logger.Error(err))
		}
	}

	if len(toAdd) > 0 || len(toRemove) > 0 {
		w.log.Info("admin reconcile: drift corrected",
			logger.Int64("group_id", groupID), logger.Int("added", len(toAdd)), logger.Int("removed", len(toRemove)))
		if w.pg != nil {
			_ = w.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
				GroupID: groupID,
				Action:  "admin_reconcile",
				Reason:  fmt.Sprintf("added %d, removed %d admin(s) to match Telegram", len(toAdd), len(toRemove)),
			})
		}
	}

	return nil
}

// diffAdmins is handleAdminReconcileTask's pure decision core — extracted
// specifically for direct unit testing without a live Telegram/Mongo round
// trip, same "pure decision function + thin I/O wrapper" shape as plan
// 032's policyOrDeleteActions. telegramAdminIDs must already exclude bot
// admins (a bot's own admin status is handleBotPromotion's Bot Registry
// concern, never group_admins).
func diffAdmins(telegramAdminIDs []int64, currentAdmins []groupsettings.Admin) (toAdd, toRemove []int64) {
	inTelegram := make(map[int64]bool, len(telegramAdminIDs))
	for _, id := range telegramAdminIDs {
		inTelegram[id] = true
	}
	inCurrent := make(map[int64]bool, len(currentAdmins))
	for _, a := range currentAdmins {
		inCurrent[a.UserID] = true
	}

	for id := range inTelegram {
		if !inCurrent[id] {
			toAdd = append(toAdd, id)
		}
	}
	for id := range inCurrent {
		if !inTelegram[id] {
			toRemove = append(toRemove, id)
		}
	}
	return toAdd, toRemove
}
