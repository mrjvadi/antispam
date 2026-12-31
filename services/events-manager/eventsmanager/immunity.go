package eventsmanager

import (
	"context"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// immunity.go is events-manager's producer-side gate (fix-court packages
// 3+8, categories 1+6): join gates, emergency mode, tabchi and blacklist
// bans must never act on a VIP, an exempt user, or a real admin/creator of
// this group. The immunity read is three-state — immune / not immune /
// unknown — and unknown (settings lookup failed or store unwired)
// suppresses the punitive action; dry-run suppresses it too. Suppression
// is logged and audit-recorded, never published.

// settingsStore is the slice of *groupsettings.Store this package uses,
// declared as an interface so tests can inject a fake snapshot/error
// without Mongo/Redis. *groupsettings.Store satisfies it.
type settingsStore interface {
	Get(ctx context.Context, groupID int64) (*groupsettings.Snapshot, error)
	CanPin(ctx context.Context, groupID, userID int64) (bool, error)
	AddAdmin(ctx context.Context, groupID int64, admin groupsettings.Admin) (*groupsettings.Snapshot, error)
	RemoveAdmin(ctx context.Context, groupID, userID int64) (*groupsettings.Snapshot, error)
}

// gateOutcome is the pure three-state read: "" allows the punitive
// action; anything else is the suppression outcome. snap == nil or
// settingsErr != nil is the unknown state.
func gateOutcome(snap *groupsettings.Snapshot, settingsErr error, userID int64) string {
	// Shared three-state gate: degraded/default snapshot is unknown.
	immunity := groupsettings.ProducerImmunityInSnapshot(snap, 0, userID, time.Now())
	switch {
	case settingsErr != nil || immunity.State == groupsettings.ImmunityUnknown:
		return "immunity_unknown"
	case immunity.State == groupsettings.ImmunityImmune:
		return "immune"
	case snap.Settings.DryRunEnabled:
		return "dry_run"
	}
	return ""
}

// punitiveAllowed decides whether one automated punitive action may be
// emitted, logging and audit-recording a suppression. Call it at the
// point an action would actually be emitted, not speculatively.
func (m *Manager) punitiveAllowed(ctx context.Context, snap *groupsettings.Snapshot, settingsErr error, userID int64, action models.ActionRequest) bool {
	outcome := gateOutcome(snap, settingsErr, userID)
	if outcome == "" {
		return true
	}
	m.log.Info("punitive action suppressed by producer gate",
		logger.String("outcome", outcome),
		logger.Int64("group_id", action.GroupID),
		logger.Int64("user_id", userID),
		logger.String("action", string(action.Action)),
	)
	if m.pg != nil {
		if err := m.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
			GroupID:           action.GroupID,
			TargetID:          userID,
			Action:            string(action.Action),
			Reason:            action.Reason,
			RuleName:          action.RuleName,
			TelegramAPIResult: outcome,
			Metadata:          map[string]any{"producer": "events-manager"},
		}); err != nil {
			m.log.Warn("producer gate audit log write failed", logger.Error(err))
		}
	}
	return false
}

// ── Gate-mute provenance ──────────────────────────────────────────────────────
//
// An unlock may only remove a mute the same gate itself imposed (court
// category 4 / A-07): a stale gate button must never lift an admin's
// punitive mute. RemovePendingGate cannot report whether the gate was
// actually pending, so each gate additionally claims a provenance marker
// when it mutes; verify consumes the marker and only unlocks when it was
// present. The marker reuses the idempotency-claim primitives already in
// shared/redisstore (no new shared surface): claiming a present marker
// fails, which is exactly the existence check, and releasing it consumes
// it. A marker that could not be registered (Redis down at gate start)
// means no unlock from that gate — fail-closed toward keeping the mute,
// which an admin can always lift by hand.

const gateMuteMarkerTTL = 30 * 24 * time.Hour

func gateMuteMarkerKey(groupID, userID int64, gate string) string {
	return fmt.Sprintf("gate-muted:%d:%d:%s", groupID, userID, gate)
}

// registerGateMute records pending-gate membership plus the provenance
// marker. Called before the mute is emitted so a verify can never race
// ahead of the record that proves the gate muted.
func (m *Manager) registerGateMute(ctx context.Context, groupID, userID int64, gate string) {
	if m.redis == nil {
		return
	}
	if err := m.redis.AddPendingGate(ctx, groupID, userID, gate); err != nil {
		m.log.Warn("AddPendingGate failed", logger.Error(err),
			logger.String("gate", gate), logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
	}
	if _, err := m.redis.TryClaimActionIdempotency(ctx, gateMuteMarkerKey(groupID, userID, gate), gateMuteMarkerTTL); err != nil {
		m.log.Warn("gate mute marker claim failed", logger.Error(err),
			logger.String("gate", gate), logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
	}
}

// consumeGateMute reports whether this gate actually muted the user (its
// marker was present) and consumes the marker. No Redis, or a Redis error,
// means provenance is unprovable: false, no unlock.
func (m *Manager) consumeGateMute(ctx context.Context, groupID, userID int64, gate string) bool {
	if m.redis == nil {
		return false
	}
	key := gateMuteMarkerKey(groupID, userID, gate)
	claimed, err := m.redis.TryClaimActionIdempotency(ctx, key, gateMuteMarkerTTL)
	if err != nil {
		m.log.Warn("gate mute marker check failed", logger.Error(err),
			logger.String("gate", gate), logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
		return false
	}
	if claimed {
		// Marker was absent: this gate never muted the user. Undo the
		// claim just made so it cannot later masquerade as provenance.
		_ = m.redis.ReleaseActionIdempotency(ctx, key)
		return false
	}
	_ = m.redis.ReleaseActionIdempotency(ctx, key)
	return true
}

// satisfyGate is the one unlock path for every join gate: it requires the
// gate's own mute provenance, removes the gate from the pending set, and
// emits ActionUnlock only when no other gate remains. Returns false when
// provenance is missing (stale button / punitive mute — nothing emitted).
func (m *Manager) satisfyGate(ctx context.Context, groupID, userID int64, gate, reason string) bool {
	if !m.consumeGateMute(ctx, groupID, userID, gate) {
		m.log.Info("gate verify without gate mute provenance — no unlock",
			logger.String("gate", gate), logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
		return false
	}
	anyRemaining, err := m.redis.RemovePendingGate(ctx, groupID, userID, gate)
	if err != nil {
		m.log.Warn("RemovePendingGate failed", logger.Error(err),
			logger.String("gate", gate), logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
		return true // provenance was real; unlock withheld until retry
	}
	if !anyRemaining {
		unmute := models.ActionRequest{GroupID: groupID, UserID: userID, Action: models.ActionUnlock, Reason: reason, RuleName: gate, Producer: "events-manager/join-gate"}
		m.emit(ctx, unmute.ActionSubject(), unmute)
	}
	return true
}
