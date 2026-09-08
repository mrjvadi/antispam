// warn.go is the executor for Definitions whose execution.kind is
// "warn_escalation" — warn.yaml, the one command in this task's batch that
// keeps a real, non-trivial piece of bespoke business logic (warn-count
// increment, threshold-triggered escalation to the group's configured
// escalation action, public announcement) that genuinely cannot be
// described declaratively.
//
// Unlike Execute (executor.go), which resolves a target, checks
// protected-target policy, then builds and publishes ONE
// models.ActionRequest itself, ExecuteWarn resolves the target and checks
// protected-target policy identically (warn IS in the old
// harmfulModerationActions set — see permissions.go — so it gets the SAME
// owner/admin protection every other harmful action does), but then hands
// off entirely to the real, unmodified
// services/command-handler/cmdhandler.handleWarn for everything else:
// AddWarn's DB counter, reading the group's warn limit/escalation policy,
// publishing either the plain warn notice or the escalation action
// (mute/kick/ban, per groupsettings.Settings.EffectiveWarnLimitAction),
// and writing warn's own audit row. None of that is reimplemented here —
// this file only reproduces handler.go's own dispatch SEQUENCE (resolve ->
// protected-target check -> handleWarn), relocated, not reimplemented.
//
// Two deliberate departures from Execute's own generic tail, both because
// they preserve a real pre-existing behavior rather than "fixing" it
// during this migration (see this task's own hard requirement #1 —
// byte-identical observable behavior):
//
//   - event.Args is passed to HandleWarn completely untouched — the real
//     handleWarn computes its own "reason" as the raw args string (with NO
//     target-token stripping when there's no reply target), unlike
//     Execute's own SplitArgsRemainder dance for ban's optional reason
//     argument. warn.yaml declares no `arguments:` at all for exactly this
//     reason: running the generic parser over event.Args here would
//     silently diverge from what handleWarn itself does with that same
//     string.
//   - a successful warn never queues the command message for cleanup
//     (compare Execute's own unconditional cleanup publish): the OLD
//     dispatch (handler.go, `if action == models.ActionWarn { ...; Ack;
//     return }`) never called cleanupCommandMessage for warn either — the
//     admin's own "اخطار" command message is left in the chat. Not fixed
//     here, same as ban.yaml/lock.yaml's own documented pre-existing gaps.
package executor

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/commandengine/resolver"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// WarnDeps is Execute's Deps plus the one additional seam ExecuteWarn
// needs. Deps is embedded (not duplicated) so ExecuteWarn can reuse
// ResolveTarget/IsProtectedTarget/PublishBestEffort/Lang exactly as
// Execute itself does, for the identical protected-target denial reply +
// command-message cleanup.
type WarnDeps struct {
	Deps

	// HandleWarn matches cmdhandler's own (*Handler).handleWarn exactly —
	// AddWarn's DB counter, escalation policy lookup, publishing the warn
	// notice or the escalation action, and writing warn's own audit row.
	// Not nil-safe by omission: a Definition with Kind == "warn_escalation"
	// but no HandleWarn configured is a caller wiring bug, reported as
	// DenyUnknownAction rather than a nil-pointer panic.
	HandleWarn func(ctx context.Context, event models.CommandEvent, targetID int64) error
}

// ExecuteWarn runs def (a Kind == "warn_escalation" Definition, see
// registry.Definition.IsWarnEscalation) against event. Mirrors
// handler.go's own dispatch sequence for models.ActionWarn exactly:
// resolve the target generically (spec.Target != TargetNone's own
// resolveTarget call), apply the SAME harmfulModerationActions protected-
// target gate ban/mute/kick share, then delegate to the real handleWarn.
func ExecuteWarn(ctx context.Context, deps WarnDeps, def *registry.Definition, event models.CommandEvent) (Result, error) {
	if deps.HandleWarn == nil {
		return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleWarn dependency configured")
	}

	action, _ := def.Action() // WARN_USER -> models.ActionWarn; Result reporting only, see this file's own doc comment.

	targetID, err := resolver.Resolve(ctx, deps.ResolveTarget, event)
	if err != nil {
		// Matches the old generic tail exactly: logged by the caller,
		// silently Acked, no user-facing reply.
		return Result{Deny: DenyTargetNotFound, Action: action}, nil
	}

	if len(def.Policy.ProtectedTargets) > 0 && targetID != 0 && deps.IsProtectedTarget != nil {
		blocked, isCreator, checkErr := deps.IsProtectedTarget(ctx, event.ChatID, event.UserID, targetID)
		if checkErr != nil {
			// Fail-open, exactly like Execute's own doc comment explains (a
			// live-Telegram lookup failing must not silently disable
			// moderation) — logged by the caller.
		} else if blocked {
			reason := DenyProtectedAdmin
			key := "cmd.mod_target_protected_admin"
			if isCreator {
				reason = DenyProtectedOwner
				key = "cmd.mod_target_protected_owner"
			}
			if deps.Lang != nil && deps.PublishBestEffort != nil {
				lang := deps.Lang(ctx, event.ChatID)
				reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, key)}
				deps.PublishBestEffort(ctx, reply.ActionSubject(), reply)
				deps.PublishBestEffort(ctx, cleanupRequest(event).ActionSubject(), cleanupRequest(event))
			}
			return Result{Deny: reason, TargetID: targetID, Action: action}, nil
		}
	}

	// Refuse a warn against one of this fleet's own accounts — the same
	// guard Execute() applies to ban/kick/mute, which this function had
	// been missing entirely.
	//
	// Found live 2026-09-03 by driving the real bot: /ban, /kick and /mute
	// aimed at a userbot account were all correctly refused, but three
	// warns still escalated into a real mute executed against that same
	// account (action-worker logged `warn limit reached — escalating` then
	// `executing action mute`). Warn is the one harmful action that reaches
	// Telegram indirectly — via HandleWarn's own threshold escalation — so
	// checking only at the escalation site would still leave the counter
	// climbing on an account that can never legitimately be punished.
	// Refusing the warn itself is what actually closes the hole.
	if len(def.Policy.ProtectedTargets) > 0 && targetID != 0 && deps.IsFleetAccount != nil {
		isFleet, checkErr := deps.IsFleetAccount(ctx, targetID)
		if checkErr != nil {
			// Fail-open, same posture as every other live lookup here.
		} else if isFleet {
			if deps.Lang != nil && deps.PublishBestEffort != nil {
				lang := deps.Lang(ctx, event.ChatID)
				reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.mod_target_protected_fleet")}
				deps.PublishBestEffort(ctx, reply.ActionSubject(), reply)
				deps.PublishBestEffort(ctx, cleanupRequest(event).ActionSubject(), cleanupRequest(event))
			}
			return Result{Deny: DenyProtectedFleet, TargetID: targetID, Action: action}, nil
		}
	}

	if err := deps.HandleWarn(ctx, event, targetID); err != nil {
		return Result{Deny: DenyPublishFailed, TargetID: targetID, Action: action}, err
	}

	return Result{TargetID: targetID, Action: action}, nil
}
