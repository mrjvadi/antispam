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
		// Known admin (passed the gate) is owed the short reason.
		replyDeny(ctx, deps.Deps, event, targetNotFoundText(langOf(ctx, deps.Deps, event.ChatID)))
		return Result{Deny: DenyTargetNotFound, Action: action}, nil
	}

	// Full immunity + fleet gate (immunity.go): warn is punitive, so
	// VIP/exempt/admin/creator refuse and unknown refuses — the warn
	// counter must never start climbing on an immune target, because
	// escalation would turn it into a mute/ban.
	if proceed, deny := gateTarget(ctx, deps.Deps, def, event, models.ActionWarn, targetID); !proceed {
		return Result{Deny: deny, TargetID: targetID, Action: action}, nil
	}

	if err := deps.HandleWarn(ctx, event, targetID); err != nil {
		return Result{Deny: DenyPublishFailed, TargetID: targetID, Action: action}, err
	}

	return Result{TargetID: targetID, Action: action}, nil
}
