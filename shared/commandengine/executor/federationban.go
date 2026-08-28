// federationban.go is the executor for Definitions whose execution.kind
// is "federation_ban_action" — federation.fban/federation.unfban (the
// final family of Phase 4 of the plan at
// /home/javad/.claude/plans/shimmying-rolling-pillow.md).
//
// Unlike federation.go's five siblings (newfed/renamefed/joinfed/
// leavefed/fedinfo, all TargetNone, no user ever resolved), fban/unfban
// resolve a REAL user target — the federation member being banned or
// unbanned — exactly like a plain-ActionType command such as ban.yaml.
// But they do NOT fit Execute's own plain shape either: there is no
// single models.ActionRequest to publish, because fban/unfban fan out
// ONE per group across every group in the caller's federation (a
// materially different axis than a single-group moderation action), and
// the whole sequence — requireFederationAdmin gating, the
// fbanFanoutWarnThreshold size refusal, the durable pgstore.FBan/UnFBan
// record, the per-group models.ActionBan/ActionUnban publish loop, the
// confirmation reply, and (fban only) the audit write — already lives
// entirely inside the real, unmodified cmdhandler.handleFBanCommand/
// handleUnFBanCommand (services/command-handler/cmdhandler/federation.go),
// including its own internal resolveTarget call. Reimplementing any of
// that here would risk exactly the kind of behavioral drift (a different
// confirmation threshold, a second independent fan-out loop) this
// migration's own hard requirements forbid.
//
// IMPORTANT — kept intentionally separate from the global-ban blacklist:
// fban/unfban's fan-out target is "every group in ONE specific
// federation" (h.pg.ListFederationGroupIDs(fed.ID)) and its durable
// record is pgstore's federation_bans table (Store.FBan/UnFBan,
// shared/pgstore/federation.go) — a completely different mechanism from
// the fleet-wide global-ban blacklist (pgstore.AddToBlacklist/
// RemoveFromBlacklist, services/action-worker/actionworker/globalban.go,
// services/dispatcher/dispatcher/blacklist.go) that an earlier,
// unrelated work-stream touched the same day this file was written. This
// file calls neither AddToBlacklist nor any global-ban code path, and
// must never be changed to.
//
// Every actual decision (federation-admin authorization, the size
// refusal, the pgstore write, the fan-out, the confirmation text, the
// audit row) still happens inside the real, injected cmdhandler functions
// (FederationBanDeps' own fields) — this file only picks which one to
// call, based on def.FederationBanOperation(), mirroring federation.go's
// own "sequence, don't reimplement" shape for its five TargetNone
// siblings.
//
// fedadmins/fedbans remain deliberately NOT migrated: both are read-only
// listings (same class as /warns, left unmigrated in Phase 3 for the same
// reason). addfedadmin/removefedadmin — while they DO resolve a real user
// target like fban/unfban — mutate a federation's admin roster with no
// per-group fan-out at all, a smaller, single-pgstore-write shape closer
// to list_membership than to this kind, so rather than speculatively
// forcing them into federation_ban_action (which exists specifically for
// the fan-out shape), they were migrated separately as a THIRD
// list_membership "list" value ("fedadmins", federation-scoped instead of
// group-scoped) — see shared/commandengine/executor/listmembership.go's
// own doc comment for the full design.
package executor

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// FederationBanDeps is Execute's Deps (embedded for consistency with
// FederationDeps/ListDeps/TitleDeps, even though ExecuteFederationBan
// never actually calls any of Execute's own dependencies — HandleFBan/
// HandleUnFBan below resolve their own target internally via the real
// cmdhandler's own resolveTarget, exactly like FederationDeps' own
// HandleNewFed et al.) plus the two real cmdhandler functions this kind
// dispatches to.
type FederationBanDeps struct {
	Deps

	// HandleFBan matches cmdhandler's own (*Handler).handleFBanCommand
	// exactly — resolves its own target, requires federation-admin
	// authorization, refuses federations at or above
	// fbanFanoutWarnThreshold groups, records the ban via pgstore.FBan,
	// fans out one models.ActionBan per group in the federation, replies,
	// and writes fban's own audit row.
	HandleFBan func(ctx context.Context, event models.CommandEvent)
	// HandleUnFBan matches cmdhandler's own (*Handler).handleUnFBanCommand
	// — same shape as HandleFBan, minus the size refusal (unfban always
	// proceeds) and the audit write (preserved exactly as-is, a real
	// pre-existing asymmetry between the two, not "fixed" here — see this
	// migration's own byte-identical-behavior discipline).
	HandleUnFBan func(ctx context.Context, event models.CommandEvent)
}

// ExecuteFederationBan runs def (a Kind == "federation_ban_action"
// Definition, see registry.Definition.IsFederationBanAction) against
// event, dispatching to the real cmdhandler function
// def.FederationBanOperation() selects. Deliberately does NOT call
// def.Action() — see command.schema.json's own doc comment on
// execution.action: there is no single models.ActionType for a
// per-federation fan-out, so this family's action symbol (if any) would
// be documentation-only, same reasoning as ExecuteFederation/
// ExecuteListMembership.
func ExecuteFederationBan(ctx context.Context, deps FederationBanDeps, def *registry.Definition, event models.CommandEvent) (Result, error) {
	switch def.FederationBanOperation() {
	case "ban":
		if deps.HandleFBan == nil {
			return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleFBan dependency configured")
		}
		deps.HandleFBan(ctx, event)
	case "unban":
		if deps.HandleUnFBan == nil {
			return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleUnFBan dependency configured")
		}
		deps.HandleUnFBan(ctx, event)
	default:
		return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: unknown federation_ban_action operation %q", def.FederationBanOperation())
	}
	return Result{}, nil
}
