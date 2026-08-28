// listmembership.go is the executor for Definitions whose execution.kind
// is "list_membership" — exempt.yaml/unexempt.yaml/addvip.yaml/
// removevip.yaml/addfedadmin.yaml/removefedadmin.yaml. Their shared shape:
// resolve a user target, then add or remove it from one named list — a
// trust tier lighter than admin, not a moderation action against the
// target, so unlike Execute/ExecuteWarn there is no protected-target
// policy at all (the old handleExemptCommand/handleVIPCommand/
// handleAddFedAdminCommand/handleRemoveFedAdminCommand never call
// isProtectedTarget), and no models.ActionRequest is ever published for
// the mutation itself (only the confirmation reply + command cleanup,
// both handled inside the real injected function).
//
// exemptions/vip are group-scoped (groupsettings.Settings.Exemptions/
// VIPs); fedadmins (this task) is the first FEDERATION-scoped list this
// kind describes — a pgstore roster (pgstore.AddFederationAdmin/
// RemoveFederationAdmin) gated by requireFederationAdmin instead of a
// groupsettings write. The dispatch mechanism below never assumes
// group-scoping itself (it only switches on the "list" string and calls
// whichever injected function that value names), so the fedadmins case
// needed no change to that mechanism — only a third case arm and a third
// pair of injected functions, exactly like exemptions/vip's own shape.
// The one real difference: HandleExempt/HandleVIP are each ONE real
// cmdhandler function taking its own `add bool` (handleExemptCommand/
// handleVIPCommand), but handleAddFedAdminCommand/
// handleRemoveFedAdminCommand are two genuinely SEPARATE real functions
// with no shared bool-parameterized entry point — HandleFedAdmin's own
// doc comment below covers the thin wrapper this needs.
//
// Every actual decision (target resolution, reason/duration stripping,
// the settings-store or pgstore add/remove call, the confirmation text,
// the cleanup publish) still happens inside the real, injected cmdhandler
// functions (ListDeps' own fields) — this file only picks which one to
// call, based on def.ListMembershipList()/def.ListMembershipDirectionAdd(),
// mirroring lock.go's own "sequence, don't reimplement" shape.
package executor

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// ListDeps is Execute's Deps (embedded for consistency with LockDeps/
// WarnDeps, even though ExecuteListMembership never actually calls any of
// Execute's own dependencies — HandleExempt/HandleVIP below resolve their
// own target internally, exactly like handleLockNameCommand's own
// self-contained shape) plus the two real cmdhandler functions this kind
// dispatches to.
type ListDeps struct {
	Deps

	// HandleExempt matches cmdhandler's own (*Handler).handleExemptCommand
	// exactly — resolves its own target, computes the reason (stripping a
	// leading bare target token when there's no reply, exactly like
	// handleWarn's own reason handling), calls
	// h.settings.AddExemption/RemoveExemption, and publishes the
	// confirmation + command-cleanup pair. add reports which direction
	// (true = exempt.yaml's "add", false = unexempt.yaml's "remove").
	HandleExempt func(ctx context.Context, event models.CommandEvent, add bool)
	// HandleVIP matches cmdhandler's own (*Handler).handleVIPCommand
	// exactly — same shape as HandleExempt, plus VIP's own optional
	// duration-as-reason parsing and scheduled-expiry side effect.
	HandleVIP func(ctx context.Context, event models.CommandEvent, add bool)
	// HandleFedAdmin does NOT match one real cmdhandler function the way
	// HandleExempt/HandleVIP do — cmdhandler has two SEPARATE real
	// functions, (*Handler).handleAddFedAdminCommand and
	// (*Handler).handleRemoveFedAdminCommand (federation.go), neither
	// taking an `add bool`. The caller (cmdhandler's own
	// engineListDeps, services/command-handler/cmdhandler/
	// commandengine.go) wires this field to a small thin DI wrapper that
	// does nothing but call whichever of the two real functions add
	// selects — no target resolution, gating, or pgstore logic is
	// reimplemented here or in that wrapper; both real functions still do
	// their own resolveTarget + requireFederationAdmin + pgstore write +
	// confirmation exactly as before.
	HandleFedAdmin func(ctx context.Context, event models.CommandEvent, add bool)
}

// ExecuteListMembership runs def (a Kind == "list_membership" Definition,
// see registry.Definition.IsListMembership) against event, dispatching to
// the real cmdhandler function for def.ListMembershipList() ("exemptions",
// "vip", or "fedadmins") with the direction def.ListMembershipDirectionAdd()
// decides.
// Deliberately does NOT call def.Action() — see command.schema.json's own
// doc comment on execution.action for why exempt/unexempt/addvip/
// removevip's action symbol is documentation-only, with no matching
// models.ActionType at all.
func ExecuteListMembership(ctx context.Context, deps ListDeps, def *registry.Definition, event models.CommandEvent) (Result, error) {
	add := def.ListMembershipDirectionAdd()
	switch def.ListMembershipList() {
	case "exemptions":
		if deps.HandleExempt == nil {
			return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleExempt dependency configured")
		}
		deps.HandleExempt(ctx, event, add)
	case "vip":
		if deps.HandleVIP == nil {
			return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleVIP dependency configured")
		}
		deps.HandleVIP(ctx, event, add)
	case "fedadmins":
		if deps.HandleFedAdmin == nil {
			return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: no HandleFedAdmin dependency configured")
		}
		deps.HandleFedAdmin(ctx, event, add)
	default:
		return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: unknown list_membership list %q", def.ListMembershipList())
	}
	return Result{}, nil
}
