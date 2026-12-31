package actionworker

import (
	"context"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// antibetrayal.go implements plan 090's Anti-Betrayal feature (ضد خیانت) —
// a rolling per-(group, admin) counter of Ban/Mute actions that admin has
// actually had executed, auto-demoting them once they restrict more members
// than the group's own configured threshold. Its own file, not folded into
// worker.go's dispatch switch — a distinct concern from action execution
// itself, matching this project's file-organization standing rule.

// shouldDemoteForAntiBetrayal is checkAntiBetrayal's pure decision half —
// split out, same convention as this codebase's own
// dispatcher.policyOrDeleteActions/dryRunAuditEntry, so the exact boundary
// rule is directly unit-testable without a live Redis/Postgres/NATS
// connection.
//
// Strict equality, not >=: the verbatim spec is "an admin who restricts
// MORE members than the threshold gets demoted" — the action that brings
// the count to exactly maxActions is still within the allowed range, only
// the next one crosses it. Because count only increases by exactly 1 per
// call (IncrAntiBetrayal), it passes through maxActions+1 exactly once per
// threshold crossing — checking equality (rather than >=) is what makes
// this fire exactly once per crossing instead of on every single action
// for the rest of the window once already over the limit.
func shouldDemoteForAntiBetrayal(count int64, maxActions int) bool {
	return count == int64(maxActions)+1
}

// checkAntiBetrayal is called from execute's success path (see the call
// site's own comment) — deliberately AFTER req has actually executed
// against Telegram, never on mere receipt/publish of the request, matching
// the plan's own requirement ("only counting when it actually executes, not
// just requested"). Best-effort throughout: any failure here only risks a
// missed or duplicate demotion, never blocks or retries the ban/mute this
// hook rides on.
func (w *Worker) checkAntiBetrayal(ctx context.Context, req models.ActionRequest) error {
	// ActorID is 0 for every automated action (Rule Engine, severity
	// ladder, warn escalation, captcha auto-kick, tabchi enforcement, ...)
	// — see models.ActionRequest.ActorID's own doc comment. Anti-Betrayal is
	// specifically about a human ADMIN mass-restricting members; an
	// automated ban/mute has no admin to demote and must never count.
	if req.ActorID == 0 {
		return nil
	}
	if req.Action != models.ActionBan && req.Action != models.ActionMute {
		return nil
	}
	if w.settings == nil || w.store == nil {
		return nil
	}

	snap, err := w.settings.Get(ctx, req.GroupID)
	if err != nil {
		w.log.Warn("anti-betrayal: settings lookup failed", logger.Error(err), logger.Int64("group_id", req.GroupID))
		return nil
	}
	if !snap.Settings.AntiBetrayalEnabled {
		return nil
	}

	windowMinutes := snap.Settings.AntiBetrayalWindowMinutes
	if windowMinutes <= 0 {
		// Belt-and-suspenders: a group enabled before the CurrentAppVersion
		// 10 backfill ran, or with a value stored as exactly 0 some other
		// way, must never divide by a zero-length window — falls back to
		// the same package default a brand-new group gets.
		windowMinutes = groupsettings.DefaultAntiBetrayalWindowMinutes
	}
	maxActions := snap.Settings.AntiBetrayalMaxActions
	if maxActions <= 0 {
		maxActions = groupsettings.DefaultAntiBetrayalMaxActions
	}

	count, err := w.store.IncrAntiBetrayal(ctx, req.GroupID, req.ActorID, time.Duration(windowMinutes)*time.Minute)
	if err != nil {
		w.log.Warn("anti-betrayal: counter increment failed", logger.Error(err),
			logger.Int64("group_id", req.GroupID), logger.Int64("actor_id", req.ActorID))
		return nil
	}

	if !shouldDemoteForAntiBetrayal(count, maxActions) {
		return nil
	}

	// count and maxActions having already crossed here is what gets
	// audited/demoted below — see shouldDemoteForAntiBetrayal's own doc
	// comment for the exact boundary rule.
	reason := fmt.Sprintf("anti-betrayal: %d ban/mute actions within %d minute(s) (limit %d)", count, windowMinutes, maxActions)
	demote := models.ActionRequest{
		GroupID:    req.GroupID,
		UserID:     req.ActorID,
		Action:     models.ActionDemote,
		Reason:     reason,
		Producer:   "action-worker/anti-betrayal",
		DecisionID: fmt.Sprintf("anti-betrayal:%d:%d:%d", req.GroupID, req.ActorID, count),
	}
	// Publishing a new ActionRequest from inside action-worker itself
	// (rather than executing the demotion inline here) mirrors this
	// package's globalban.go fan-out pattern — one more independent
	// request through the normal gate/bot-selection/retry pipeline, where
	// the creator-immunity gate and the terminal audit row live. There is
	// deliberately no pre-execution audit row here anymore: an audit row
	// written before the demote (and kept even when publishing failed)
	// recorded a demotion that never happened (fix-COURT.md D-13).
	if w.pub == nil {
		return fmt.Errorf("anti-betrayal: publisher unavailable, demote not published")
	}
	if err := w.pub.Publish(ctx, demote.ActionSubject(), demote); err != nil {
		return fmt.Errorf("anti-betrayal: demote publish: %w", err)
	}
	w.log.Warn("anti-betrayal: demote published",
		logger.Int64("group_id", req.GroupID), logger.Int64("actor_id", req.ActorID),
		logger.Int64("count", count), logger.Int("max_actions", maxActions),
		logger.String("producer", demote.Producer), logger.String("decision_id", demote.DecisionID))

	// Clears the counter so a straggling action queued just before this
	// demotion actually applies doesn't immediately re-trigger a second
	// ActionDemote publish — see ResetAntiBetrayal's own doc comment.
	if err := w.store.ResetAntiBetrayal(ctx, req.GroupID, req.ActorID); err != nil {
		w.log.Warn("anti-betrayal: counter reset failed", logger.Error(err),
			logger.Int64("group_id", req.GroupID), logger.Int64("actor_id", req.ActorID))
	}
	return nil
}
