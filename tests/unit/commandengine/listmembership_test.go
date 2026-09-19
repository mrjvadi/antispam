// listmembership_test.go exercises users.exempt/users.unexempt/
// users.addvip/users.removevip/federation.addfedadmin/
// federation.removefedadmin end to end — the "list_membership" shape this
// task (Phase 3) adds, and this later task extends across a federation
// scope (see ban_test.go's own package doc comment for the general
// fake-Deps testing philosophy this file follows identically).
//
// The real list-mutation logic (target resolution, reason/duration
// stripping, the groupsettings.Store/pgstore add/remove call, confirmation
// text) lives entirely inside the real, unmodified
// cmdhandler.handleExemptCommand/handleVIPCommand/
// handleAddFedAdminCommand/handleRemoveFedAdminCommand — not reimplemented
// or re-tested here. This file proves executor.ExecuteListMembership's OWN
// dispatch: which real function it calls, with which direction, for each
// of the six migrated commands — exactly like lock_test.go proves
// executor.ExecuteLock's own sequencing without re-testing
// handleLockNameCommand itself.
package commandengine_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

type listCall struct {
	event models.CommandEvent
	add   bool
}

type spyListDeps struct {
	spyDeps

	exemptCalls   []listCall
	vipCalls      []listCall
	fedAdminCalls []listCall
}

func (s *spyListDeps) deps() executor.ListDeps {
	return executor.ListDeps{
		Deps: s.spyDeps.deps(),
		HandleExempt: func(ctx context.Context, event models.CommandEvent, add bool) {
			s.exemptCalls = append(s.exemptCalls, listCall{event, add})
		},
		HandleVIP: func(ctx context.Context, event models.CommandEvent, add bool) {
			s.vipCalls = append(s.vipCalls, listCall{event, add})
		},
		HandleFedAdmin: func(ctx context.Context, event models.CommandEvent, add bool) {
			s.fedAdminCalls = append(s.fedAdminCalls, listCall{event, add})
		},
	}
}

func listEvent(cmd, args string) models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   cmd,
		Args:      args,
	}
}

func TestExemptPipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "exempt")
	if !h.IsListMembership() {
		t.Fatal("exempt.yaml must be Kind == list_membership")
	}
	if got := h.ListMembershipList(); got != "exemptions" {
		t.Fatalf("ListMembershipList() = %q, want exemptions", got)
	}
	if !h.ListMembershipDirectionAdd() {
		t.Fatal("exempt.yaml direction must be \"add\"")
	}
}

func TestUnexemptPipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "unexempt")
	if !h.IsListMembership() {
		t.Fatal("unexempt.yaml must be Kind == list_membership")
	}
	if got := h.ListMembershipList(); got != "exemptions" {
		t.Fatalf("ListMembershipList() = %q, want exemptions", got)
	}
	if h.ListMembershipDirectionAdd() {
		t.Fatal("unexempt.yaml direction must be \"remove\"")
	}
}

func TestAddVIPPipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "addvip")
	if !h.IsListMembership() {
		t.Fatal("addvip.yaml must be Kind == list_membership")
	}
	if got := h.ListMembershipList(); got != "vip" {
		t.Fatalf("ListMembershipList() = %q, want vip", got)
	}
	if !h.ListMembershipDirectionAdd() {
		t.Fatal("addvip.yaml direction must be \"add\"")
	}
}

func TestRemoveVIPPipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "removevip")
	if !h.IsListMembership() {
		t.Fatal("removevip.yaml must be Kind == list_membership")
	}
	if got := h.ListMembershipList(); got != "vip" {
		t.Fatalf("ListMembershipList() = %q, want vip", got)
	}
	if h.ListMembershipDirectionAdd() {
		t.Fatal("removevip.yaml direction must be \"remove\"")
	}
}

// TestExecuteListMembership_ExemptCallsHandleExemptAdd covers exempt.yaml
// end to end through ExecuteListMembership: HandleExempt must be called
// with add == true, HandleVIP must never fire, and no
// models.ActionRequest is ever published directly by the executor itself
// (the real handleExemptCommand does its own confirm/cleanup publish
// internally — invisible to this spy, matching production).
func TestExecuteListMembership_ExemptCallsHandleExemptAdd(t *testing.T) {
	h := initEngineFor(t, "exempt")
	event := listEvent("exempt", "spam reports")
	event.ReplyToID = 999
	event.TargetID = 4242

	spy := &spyListDeps{}
	result, err := executor.ExecuteListMembership(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteListMembership() = %+v, %v", result, err)
	}
	if len(spy.exemptCalls) != 1 || !spy.exemptCalls[0].add {
		t.Fatalf("expected HandleExempt(add=true), got %+v", spy.exemptCalls)
	}
	if spy.exemptCalls[0].event.Args != "spam reports" {
		t.Fatalf("HandleExempt's event.Args = %q, want untouched %q", spy.exemptCalls[0].event.Args, "spam reports")
	}
	if len(spy.vipCalls) != 0 {
		t.Fatal("HandleVIP must never fire for exempt.yaml")
	}
	if len(spy.published) != 0 {
		t.Fatal("ExecuteListMembership must never publish a models.ActionRequest directly")
	}
}

// TestExecuteListMembership_UnexemptCallsHandleExemptRemove covers
// unexempt.yaml: same real function (HandleExempt), opposite direction.
func TestExecuteListMembership_UnexemptCallsHandleExemptRemove(t *testing.T) {
	h := initEngineFor(t, "unexempt")
	event := listEvent("unexempt", "")
	event.TargetID = 4242

	spy := &spyListDeps{}
	result, err := executor.ExecuteListMembership(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteListMembership() = %+v, %v", result, err)
	}
	if len(spy.exemptCalls) != 1 || spy.exemptCalls[0].add {
		t.Fatalf("expected HandleExempt(add=false), got %+v", spy.exemptCalls)
	}
}

// TestExecuteListMembership_AddVIPCallsHandleVIPAdd covers addvip.yaml:
// the DIFFERENT real function (HandleVIP, not HandleExempt) fires.
func TestExecuteListMembership_AddVIPCallsHandleVIPAdd(t *testing.T) {
	h := initEngineFor(t, "addvip")
	event := listEvent("addvip", "1h")
	event.TargetID = 777

	spy := &spyListDeps{}
	result, err := executor.ExecuteListMembership(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteListMembership() = %+v, %v", result, err)
	}
	if len(spy.vipCalls) != 1 || !spy.vipCalls[0].add {
		t.Fatalf("expected HandleVIP(add=true), got %+v", spy.vipCalls)
	}
	if spy.vipCalls[0].event.Args != "1h" {
		t.Fatalf("HandleVIP's event.Args = %q, want untouched %q", spy.vipCalls[0].event.Args, "1h")
	}
	if len(spy.exemptCalls) != 0 {
		t.Fatal("HandleExempt must never fire for addvip.yaml")
	}
}

// TestExecuteListMembership_RemoveVIPCallsHandleVIPRemove covers
// removevip.yaml: same real function (HandleVIP), opposite direction.
func TestExecuteListMembership_RemoveVIPCallsHandleVIPRemove(t *testing.T) {
	h := initEngineFor(t, "removevip")
	event := listEvent("removevip", "")
	event.TargetID = 777

	spy := &spyListDeps{}
	result, err := executor.ExecuteListMembership(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteListMembership() = %+v, %v", result, err)
	}
	if len(spy.vipCalls) != 1 || spy.vipCalls[0].add {
		t.Fatalf("expected HandleVIP(add=false), got %+v", spy.vipCalls)
	}
}

// TestAddFedAdminPipeline_ResolvesThroughEngine and
// TestRemoveFedAdminPipeline_ResolvesThroughEngine pin addfedadmin.yaml/
// removefedadmin.yaml's Kind/list/direction, mirroring the four
// exempt/unexempt/addvip/removevip pipeline tests above — the last
// federation sub-family, migrated as a THIRD list_membership "list" value
// ("fedadmins", federation-scoped) rather than a new kind, see
// listmembership.go's own doc comment for why.
func TestAddFedAdminPipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "addfedadmin")
	if !h.IsListMembership() {
		t.Fatal("addfedadmin.yaml must be Kind == list_membership")
	}
	if got := h.ListMembershipList(); got != "fedadmins" {
		t.Fatalf("ListMembershipList() = %q, want fedadmins", got)
	}
	if !h.ListMembershipDirectionAdd() {
		t.Fatal("addfedadmin.yaml direction must be \"add\"")
	}
}

func TestRemoveFedAdminPipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "removefedadmin")
	if !h.IsListMembership() {
		t.Fatal("removefedadmin.yaml must be Kind == list_membership")
	}
	if got := h.ListMembershipList(); got != "fedadmins" {
		t.Fatalf("ListMembershipList() = %q, want fedadmins", got)
	}
	if h.ListMembershipDirectionAdd() {
		t.Fatal("removefedadmin.yaml direction must be \"remove\"")
	}
}

// TestAddFedAdminPermission_MatchesOldRegistry and
// TestRemoveFedAdminPermission_MatchesOldRegistry pin the permission bit
// each YAML resolves to onto the exact same groupsettings.PermConfig bit
// the OLD shared/commands/commands.go registry entry used ({ID:
// AddFedAdmin, Perm: PermConfig}, {ID: RemoveFedAdmin, Perm: PermConfig})
// — mirrors federationban_test.go's own
// TestFbanPermission_MatchesOldRegistry for the same reason: a typo here
// would silently misroute a live command's permission gate.
func TestAddFedAdminPermission_MatchesOldRegistry(t *testing.T) {
	def := initEngineFor(t, commands.AddFedAdmin)
	spec, err := def.ToLegacySpec(commands.Spec{ID: commands.AddFedAdmin, Perm: groupsettings.PermConfig}, true)
	if err != nil {
		t.Fatalf("ToLegacySpec() error = %v", err)
	}
	if spec.Perm != groupsettings.PermConfig {
		t.Fatalf("addfedadmin.yaml permission = %v, want groupsettings.PermConfig", spec.Perm)
	}
}

func TestRemoveFedAdminPermission_MatchesOldRegistry(t *testing.T) {
	def := initEngineFor(t, commands.RemoveFedAdmin)
	spec, err := def.ToLegacySpec(commands.Spec{ID: commands.RemoveFedAdmin, Perm: groupsettings.PermConfig}, true)
	if err != nil {
		t.Fatalf("ToLegacySpec() error = %v", err)
	}
	if spec.Perm != groupsettings.PermConfig {
		t.Fatalf("removefedadmin.yaml permission = %v, want groupsettings.PermConfig", spec.Perm)
	}
}

// TestExecuteListMembership_AddFedAdminCallsHandleFedAdminAdd covers
// addfedadmin.yaml end to end through ExecuteListMembership:
// HandleFedAdmin must be called with add == true, neither HandleExempt
// nor HandleVIP must ever fire, and no models.ActionRequest is ever
// published directly by the executor itself (the real
// handleAddFedAdminCommand does its own requireFederationAdmin gate +
// pgstore write + confirm internally — invisible to this spy, matching
// production).
func TestExecuteListMembership_AddFedAdminCallsHandleFedAdminAdd(t *testing.T) {
	h := initEngineFor(t, "addfedadmin")
	event := listEvent("addfedadmin", "")
	event.TargetID = 4242

	spy := &spyListDeps{}
	result, err := executor.ExecuteListMembership(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteListMembership() = %+v, %v", result, err)
	}
	if len(spy.fedAdminCalls) != 1 || !spy.fedAdminCalls[0].add {
		t.Fatalf("expected HandleFedAdmin(add=true), got %+v", spy.fedAdminCalls)
	}
	if spy.fedAdminCalls[0].event.TargetID != 4242 {
		t.Fatalf("HandleFedAdmin's event.TargetID = %d, want untouched 4242", spy.fedAdminCalls[0].event.TargetID)
	}
	if len(spy.exemptCalls) != 0 || len(spy.vipCalls) != 0 {
		t.Fatal("HandleExempt/HandleVIP must never fire for addfedadmin.yaml")
	}
	if len(spy.published) != 0 {
		t.Fatal("ExecuteListMembership must never publish a models.ActionRequest directly")
	}
}

// TestExecuteListMembership_RemoveFedAdminCallsHandleFedAdminRemove
// covers removefedadmin.yaml: same real dispatch target
// (HandleFedAdmin), opposite direction.
func TestExecuteListMembership_RemoveFedAdminCallsHandleFedAdminRemove(t *testing.T) {
	h := initEngineFor(t, "removefedadmin")
	event := listEvent("removefedadmin", "")
	event.TargetID = 4242

	spy := &spyListDeps{}
	result, err := executor.ExecuteListMembership(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteListMembership() = %+v, %v", result, err)
	}
	if len(spy.fedAdminCalls) != 1 || spy.fedAdminCalls[0].add {
		t.Fatalf("expected HandleFedAdmin(add=false), got %+v", spy.fedAdminCalls)
	}
	if len(spy.exemptCalls) != 0 || len(spy.vipCalls) != 0 {
		t.Fatal("HandleExempt/HandleVIP must never fire for removefedadmin.yaml")
	}
}

// TestExecuteListMembership_FedAdminMissingDepsIsUnknownAction pins the
// fail-closed wiring-bug behavior (a "fedadmins" list_membership
// Definition but no HandleFedAdmin configured) rather than a nil-pointer
// panic — mirrors federationban_test.go's own
// TestExecuteFederationBan_MissingDepsIsUnknownAction.
func TestExecuteListMembership_FedAdminMissingDepsIsUnknownAction(t *testing.T) {
	h := initEngineFor(t, "addfedadmin")
	result, err := executor.ExecuteListMembership(context.Background(), executor.ListDeps{}, h, listEvent("addfedadmin", ""))
	if err == nil {
		t.Fatal("expected an error when HandleFedAdmin is not configured")
	}
	if result.Deny != executor.DenyUnknownAction {
		t.Fatalf("result.Deny = %q, want DenyUnknownAction", result.Deny)
	}
}
