// scheduledpost.go is the executor for Definitions whose execution.kind is
// "scheduled_post_action" — scheduling.schedulepost (Phase 4 of the plan
// at /home/javad/.claude/plans/shimmying-rolling-pillow.md).
//
// schedulepost creates a new recurring/one-shot scheduled post
// (services/command-handler/cmdhandler/scheduledposts.go's own
// parseSchedulePostArgs + parseTemplateArgs, a pgstore.CreateScheduledPost
// write, and a shared/scheduler.Store.Schedule call) — a TargetMessage
// command (it may read a photo/caption off the replied-to message, see
// shared/commands/commands.go's OLD registry entry: {ID: SchedulePost,
// Target: TargetMessage}) that never resolves a user target and never
// publishes a models.ActionRequest for the mutation itself, matching
// federation_action's/custom_title's own "delegate entirely, don't
// reimplement" shape.
//
// listposts/pausepost/resumepost/cancelpost are DELIBERATELY NOT part of
// this kind — this task's own triage found each of them to be either a
// read-only listing (listposts) or an id-keyed status mutation
// (pausepost/resumepost/cancelpost, all built on resolveOwnedPost: parse a
// numeric post id out of Args, confirm it belongs to the calling group)
// with no real declarative-metadata benefit — the same shape class this
// project has already left unmigrated for /warns (Phase 3) and
// allowlists.go's commands (Phase 3/4). They keep their existing dispatch
// in handler.go's own switch, untouched by this task.
//
// Every actual decision (delay/interval parsing, template/button parsing,
// the pgstore write, the scheduler.Schedule call, the confirmation text)
// still happens inside the real, injected cmdhandler function
// (ScheduledPostDeps' own HandleSchedulePost field) — this file only
// picks it, based on def.ScheduledPostOperation(), mirroring
// federation.go's own "sequence, don't reimplement" shape.
package executor

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// ScheduledPostDeps is Execute's Deps (embedded for consistency with
// FederationDeps/TitleDeps, even though ExecuteScheduledPost never
// actually calls any of Execute's own dependencies — HandleSchedulePost
// below computes its own delay/text/buttons and does its own pgstore
// write + confirmation reply internally, exactly like
// FederationDeps.HandleNewFed's own self-contained shape) plus the one
// real cmdhandler function this kind dispatches to.
type ScheduledPostDeps struct {
	Deps

	// HandleSchedulePost matches cmdhandler's own
	// (*Handler).handleSchedulePostCommand exactly — parses the
	// delay/interval + text/buttons (or the replied-to message's
	// photo/caption), creates the pgstore.ScheduledPost row, schedules its
	// first fire via shared/scheduler.Store, and publishes the
	// confirmation + command-cleanup pair.
	HandleSchedulePost func(ctx context.Context, event models.CommandEvent)
}

// ExecuteScheduledPost runs def (a Kind == "scheduled_post_action"
// Definition, see registry.Definition.IsScheduledPostAction) against
// event, dispatching to the real cmdhandler function
// def.ScheduledPostOperation() selects. Deliberately does NOT call
// def.Action() — see command.schema.json's own doc comment on
// execution.action for why this family's action symbol is
// documentation-only, with no matching models.ActionType at all.
func ExecuteScheduledPost(ctx context.Context, deps ScheduledPostDeps, def *registry.Definition, event models.CommandEvent) (Result, error) {
	switch def.ScheduledPostOperation() {
	case "create":
		if deps.HandleSchedulePost == nil {
			return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleSchedulePost dependency configured")
		}
		deps.HandleSchedulePost(ctx, event)
	default:
		return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: unknown scheduled_post_action operation %q", def.ScheduledPostOperation())
	}
	return Result{}, nil
}
