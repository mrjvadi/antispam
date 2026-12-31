package dispatcher

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// immunity.go is dispatcher's producer-side gate (fix-court packages 3+8,
// categories 1+6): a structural lock or the global blacklist must never
// build a punitive action against a VIP, an exempt user, a real admin of
// this group (the creator is recorded in Snapshot.Admins with full
// permissions), or an anonymous admin (sender_chat). The read is
// three-state — immune / not immune / unknown — and unknown (no snapshot:
// settings store unwired or the lookup failed) suppresses the punitive
// action exactly like immunity does; a default snapshot without the
// immunity lists is never a basis for punishment. Dry-run suppression
// lives in the same gate so every dispatcher producer shares one exit.

// gateOutcome is why a punitive action was suppressed, "" when allowed.
type gateOutcome string

const (
	gateAllowed gateOutcome = ""
	gateImmune  gateOutcome = "immune"
	gateUnknown gateOutcome = "immunity_unknown"
	gateDryRun  gateOutcome = "dry_run"
)

// punitiveGate decides whether one automated punitive action may be
// published. snap == nil means the immunity read is unknown. anonymous
// (sender_chat) is always immune. A suppressed action is logged and, when
// Postgres is wired, audit-recorded with the outcome — never published.
func (d *Dispatcher) punitiveGate(ctx context.Context, snap *groupsettings.Snapshot, userID int64, anonymous bool, action models.ActionRequest) bool {
	// Shared three-state gate: a degraded/default or mismatched snapshot
	// is unknown and suppresses exactly like immunity does.
	immunity := groupsettings.ProducerImmunityInSnapshot(snap, action.GroupID, userID, time.Now())
	outcome := gateAllowed
	switch {
	case anonymous:
		outcome = gateImmune
	case immunity.State == groupsettings.ImmunityUnknown:
		outcome = gateUnknown
	case immunity.State == groupsettings.ImmunityImmune:
		outcome = gateImmune
	case snap.Settings.DryRunEnabled:
		outcome = gateDryRun
	}
	if outcome == gateAllowed {
		return true
	}
	d.log.Info("punitive action suppressed by producer gate",
		logger.String("outcome", string(outcome)),
		logger.Int64("group_id", action.GroupID),
		logger.Int64("user_id", userID),
		logger.Int64("message_id", action.MessageID),
		logger.String("action", string(action.Action)),
	)
	if d.pg != nil {
		entry := pgstore.AuditEntry{
			GroupID:           action.GroupID,
			TargetID:          userID,
			Action:            string(action.Action),
			Reason:            action.Reason,
			RuleName:          action.RuleName,
			TelegramAPIResult: string(outcome),
			TraceID:           tracer.TraceIDFromContext(ctx),
			Metadata:          map[string]any{"message_id": action.MessageID, "producer": "dispatcher"},
		}
		if err := d.pg.WriteAuditLog(ctx, entry); err != nil {
			d.log.Warn("producer gate audit log write failed", logger.Error(err))
		}
	}
	return false
}
