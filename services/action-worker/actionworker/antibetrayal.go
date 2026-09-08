package actionworker

import (
	"context"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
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
func (w *Worker) checkAntiBetrayal(ctx context.Context, req models.ActionRequest) {
	// ActorID is 0 for every automated action (Rule Engine, severity
	// ladder, warn escalation, captcha auto-kick, tabchi enforcement, ...)
	// — see models.ActionRequest.ActorID's own doc comment. Anti-Betrayal is
	// specifically about a human ADMIN mass-restricting members; an
	// automated ban/mute has no admin to demote and must never count.
	if req.ActorID == 0 {
		return
	}
	if req.Action != models.ActionBan && req.Action != models.ActionMute {
		return
	}
	if w.settings == nil || w.store == nil {
		return
	}

	snap, err := w.settings.Get(ctx, req.GroupID)
	if err != nil {
		w.log.Warn("anti-betrayal: settings lookup failed", logger.Error(err), logger.Int64("group_id", req.GroupID))
		return
	}
	if !snap.Settings.AntiBetrayalEnabled {
		return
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
		return
	}

	if !shouldDemoteForAntiBetrayal(count, maxActions) {
		return
	}

	// count and maxActions having already crossed here is what gets
	// audited/demoted below — see shouldDemoteForAntiBetrayal's own doc
	// comment for the exact boundary rule.
	reason := fmt.Sprintf("anti-betrayal: %d ban/mute actions within %d minute(s) (limit %d)", count, windowMinutes, maxActions)
	demote := models.ActionRequest{
		GroupID: req.GroupID,
		UserID:  req.ActorID,
		Action:  models.ActionDemote,
		Reason:  reason,
	}
	if w.pub != nil {
		// Publishing a new ActionRequest from inside action-worker itself
		// (rather than executing the demotion inline here) mirrors this
		// same package's existing globalban.go fan-out pattern — one more
		// independent request through the normal bot-selection/retry
		// pipeline, not a second, parallel execution path.
		if err := w.pub.Publish(ctx, demote.ActionSubject(), demote); err != nil {
			w.log.Warn("anti-betrayal: demote publish failed", logger.Error(err),
				logger.Int64("group_id", req.GroupID), logger.Int64("actor_id", req.ActorID))
		}
	}

	if w.pg != nil {
		_ = w.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
			GroupID:  req.GroupID,
			TargetID: req.ActorID,
			// ActorID stays 0 (system-triggered, no human actor) — matches
			// how the audit rows for other automated moderation decisions in
			// this file (aggregation.go, automatedwarn.go) are already
			// written.
			Action: "anti_betrayal_demote",
			Reason: reason,
			Metadata: map[string]any{
				"count":           count,
				"window_minutes":  windowMinutes,
				"max_actions":     maxActions,
				"trigger_action":  string(req.Action),
				"trigger_message": req.MessageID,
			},
		})
	}

	// Clears the counter so a straggling action queued just before this
	// demotion actually applies doesn't immediately re-trigger a second
	// ActionDemote publish — see ResetAntiBetrayal's own doc comment.
	if err := w.store.ResetAntiBetrayal(ctx, req.GroupID, req.ActorID); err != nil {
		w.log.Warn("anti-betrayal: counter reset failed", logger.Error(err),
			logger.Int64("group_id", req.GroupID), logger.Int64("actor_id", req.ActorID))
	}
}
