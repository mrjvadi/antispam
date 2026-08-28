// federation.go is the executor for Definitions whose execution.kind is
// "federation_action" — federation.newfed/renamefed/joinfed/leavefed/
// fedinfo (Phase 4 of the plan at
// /home/javad/.claude/plans/shimmying-rolling-pillow.md). These five are
// the "clear single-action shapes" of the federation command family: each
// resolves NO user target at all (TargetNone, matching the OLD
// shared/commands/commands.go registry entries exactly) and does its own
// pgstore federation-table read/write, replying once with locale text.
//
// fedadmins/fedbans/addfedadmin/removefedadmin/fban/unfban are
// deliberately NOT part of this kind: addfedadmin/removefedadmin/fban/
// unfban resolve a real user target via resolveTarget (a materially
// different shape from these five). fban/unfban additionally fan out a
// models.ActionRequest per group in the federation, and have since been
// migrated onto their own "federation_ban_action" kind (see
// executor/federationban.go). fedadmins/fedbans (read-only listings) and
// addfedadmin/removefedadmin (a single-pgstore-write admin-roster
// mutation, no fan-out) remain unmigrated — see federationban.go's own
// doc comment for why they were triaged out.
//
// Every actual decision (which federation, admin/owner authorization via
// requireFederationAdmin, the pgstore.Store call, the confirmation text)
// still happens inside the real, injected cmdhandler functions
// (FederationDeps' own fields) — this file only picks which one to call,
// based on def.FederationOperation(), mirroring listmembership.go's own
// "sequence, don't reimplement" shape.
package executor

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// FederationDeps is Execute's Deps (embedded for consistency with
// LockDeps/WarnDeps/ListDeps/TitleDeps, even though ExecuteFederation
// never actually calls any of Execute's own dependencies — every
// HandleXxx field below resolves nothing, publishes its own reply
// internally, and needs no user target at all) plus the five real
// cmdhandler functions this kind dispatches to.
type FederationDeps struct {
	Deps

	// HandleNewFed matches cmdhandler's own (*Handler).handleNewFedCommand
	// — creates a new federation owned by the caller.
	HandleNewFed func(ctx context.Context, event models.CommandEvent)
	// HandleRenameFed matches cmdhandler's own
	// (*Handler).handleRenameFedCommand — requires requireFederationAdmin.
	HandleRenameFed func(ctx context.Context, event models.CommandEvent)
	// HandleJoinFed matches cmdhandler's own (*Handler).handleJoinFedCommand
	// — joins the current group to a federation by numeric id.
	HandleJoinFed func(ctx context.Context, event models.CommandEvent)
	// HandleLeaveFed matches cmdhandler's own
	// (*Handler).handleLeaveFedCommand — removes the current group from its
	// federation.
	HandleLeaveFed func(ctx context.Context, event models.CommandEvent)
	// HandleFedInfo matches cmdhandler's own (*Handler).handleFedInfoCommand
	// — read-only info card for the current group's federation.
	HandleFedInfo func(ctx context.Context, event models.CommandEvent)
}

// ExecuteFederation runs def (a Kind == "federation_action" Definition,
// see registry.Definition.IsFederationAction) against event, dispatching
// to the real cmdhandler function def.FederationOperation() selects.
// Deliberately does NOT call def.Action() — see command.schema.json's own
// doc comment on execution.action for why this family's action symbol is
// documentation-only, with no matching models.ActionType at all.
func ExecuteFederation(ctx context.Context, deps FederationDeps, def *registry.Definition, event models.CommandEvent) (Result, error) {
	switch def.FederationOperation() {
	case "create":
		if deps.HandleNewFed == nil {
			return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleNewFed dependency configured")
		}
		deps.HandleNewFed(ctx, event)
	case "rename":
		if deps.HandleRenameFed == nil {
			return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleRenameFed dependency configured")
		}
		deps.HandleRenameFed(ctx, event)
	case "join":
		if deps.HandleJoinFed == nil {
			return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleJoinFed dependency configured")
		}
		deps.HandleJoinFed(ctx, event)
	case "leave":
		if deps.HandleLeaveFed == nil {
			return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleLeaveFed dependency configured")
		}
		deps.HandleLeaveFed(ctx, event)
	case "info":
		if deps.HandleFedInfo == nil {
			return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleFedInfo dependency configured")
		}
		deps.HandleFedInfo(ctx, event)
	default:
		return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: unknown federation_action operation %q", def.FederationOperation())
	}
	return Result{}, nil
}
