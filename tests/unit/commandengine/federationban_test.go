// federationban_test.go exercises federation.fban/federation.unfban end
// to end — the "federation_ban_action" shape this task adds (see
// ban_test.go's own package doc comment for the general fake-Deps testing
// philosophy this file follows identically).
//
// The real fban/unfban logic (requireFederationAdmin gating, the
// fbanFanoutWarnThreshold size refusal, the pgstore.FBan/UnFBan record,
// the per-group models.ActionBan/ActionUnban fan-out, the confirmation
// text) lives entirely inside the real, unmodified
// cmdhandler.handleFBanCommand/handleUnFBanCommand — not reimplemented or
// re-tested here. This file proves executor.ExecuteFederationBan's OWN
// dispatch: which real function it calls for each of the two migrated
// commands, exactly like federation_test.go proves
// executor.ExecuteFederation's own sequencing.
package commandengine_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

type spyFederationBanDeps struct {
	spyDeps

	fbanCalls   []models.CommandEvent
	unfbanCalls []models.CommandEvent
}

func (s *spyFederationBanDeps) deps() executor.FederationBanDeps {
	return executor.FederationBanDeps{
		Deps: s.spyDeps.deps(),
		HandleFBan: func(ctx context.Context, event models.CommandEvent) {
			s.fbanCalls = append(s.fbanCalls, event)
		},
		HandleUnFBan: func(ctx context.Context, event models.CommandEvent) {
			s.unfbanCalls = append(s.unfbanCalls, event)
		},
	}
}

func fbanEvent(cmd, args string) models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   cmd,
		Args:      args,
	}
}

// TestFederationBanPipelines_ResolveThroughEngine pins fban.yaml/
// unfban.yaml's Kind and operation, mirroring
// TestFederationPipelines_ResolveThroughEngine (federation_test.go).
func TestFederationBanPipelines_ResolveThroughEngine(t *testing.T) {
	cases := []struct {
		legacyID  string
		operation string
	}{
		{"fban", "ban"},
		{"unfban", "unban"},
	}
	for _, c := range cases {
		def := initEngineFor(t, commands.ID(c.legacyID))
		if !def.IsFederationBanAction() {
			t.Errorf("%s.yaml must be Kind == federation_ban_action", c.legacyID)
		}
		if got := def.FederationBanOperation(); got != c.operation {
			t.Errorf("%s.yaml: FederationBanOperation() = %q, want %q", c.legacyID, got, c.operation)
		}
	}
}

// TestFbanPermission_MatchesOldRegistry pins the permission bit fban.yaml
// resolves to onto the exact same groupsettings.PermConfig bit the OLD
// shared/commands/commands.go registry entry ({ID: FBan, Perm:
// PermConfig}) used — a typo here would silently misroute a live
// federation-ban command's permission gate, see registry/symbols.go's own
// doc comment on why this table gets the same discipline as every other
// permission bit in this codebase.
func TestFbanPermission_MatchesOldRegistry(t *testing.T) {
	def := initEngineFor(t, commands.FBan)
	spec, err := def.ToLegacySpec(commands.Spec{ID: commands.FBan, Perm: groupsettings.PermConfig}, true)
	if err != nil {
		t.Fatalf("ToLegacySpec() error = %v", err)
	}
	if spec.Perm != groupsettings.PermConfig {
		t.Fatalf("fban.yaml permission = %v, want groupsettings.PermConfig", spec.Perm)
	}
}

func TestUnfbanPermission_MatchesOldRegistry(t *testing.T) {
	def := initEngineFor(t, commands.UnFBan)
	spec, err := def.ToLegacySpec(commands.Spec{ID: commands.UnFBan, Perm: groupsettings.PermConfig}, true)
	if err != nil {
		t.Fatalf("ToLegacySpec() error = %v", err)
	}
	if spec.Perm != groupsettings.PermConfig {
		t.Fatalf("unfban.yaml permission = %v, want groupsettings.PermConfig", spec.Perm)
	}
}

// TestExecuteFederationBan_FbanCallsHandleFBan covers fban.yaml end to
// end through ExecuteFederationBan: HandleFBan must be called (with the
// event untouched), HandleUnFBan must never fire, and no
// models.ActionRequest is ever published directly by the executor itself
// (the real handleFBanCommand does its own per-group fan-out + confirm +
// audit internally — invisible to this spy, matching production; see
// federationban.go's own doc comment for why reimplementing any of that
// here would risk behavioral drift from the real fbanFanoutWarnThreshold
// gate).
func TestExecuteFederationBan_FbanCallsHandleFBan(t *testing.T) {
	def := initEngineFor(t, commands.FBan)
	event := fbanEvent("fban", "spam ring")
	event.TargetID = 4242

	spy := &spyFederationBanDeps{}
	result, err := executor.ExecuteFederationBan(context.Background(), spy.deps(), def, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteFederationBan() = %+v, %v", result, err)
	}
	if len(spy.fbanCalls) != 1 {
		t.Fatalf("expected exactly 1 call to HandleFBan, got %d", len(spy.fbanCalls))
	}
	if spy.fbanCalls[0].Args != "spam ring" || spy.fbanCalls[0].TargetID != 4242 {
		t.Fatalf("HandleFBan's event = %+v, want untouched original event", spy.fbanCalls[0])
	}
	if len(spy.unfbanCalls) != 0 {
		t.Fatal("HandleUnFBan must never fire for fban.yaml")
	}
	if len(spy.published) != 0 || len(spy.bestEffort) != 0 {
		t.Error("ExecuteFederationBan must never publish a models.ActionRequest directly — the real handler does its own per-group fan-out")
	}
}

// TestExecuteFederationBan_UnfbanCallsHandleUnFBan covers unfban.yaml:
// the DIFFERENT real function (HandleUnFBan, not HandleFBan) fires.
func TestExecuteFederationBan_UnfbanCallsHandleUnFBan(t *testing.T) {
	def := initEngineFor(t, commands.UnFBan)
	event := fbanEvent("unfban", "")
	event.TargetID = 777

	spy := &spyFederationBanDeps{}
	result, err := executor.ExecuteFederationBan(context.Background(), spy.deps(), def, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteFederationBan() = %+v, %v", result, err)
	}
	if len(spy.unfbanCalls) != 1 {
		t.Fatalf("expected exactly 1 call to HandleUnFBan, got %d", len(spy.unfbanCalls))
	}
	if len(spy.fbanCalls) != 0 {
		t.Fatal("HandleFBan must never fire for unfban.yaml")
	}
	if len(spy.published) != 0 || len(spy.bestEffort) != 0 {
		t.Error("ExecuteFederationBan must never publish a models.ActionRequest directly")
	}
}

// TestExecuteFederationBan_MissingDepsIsUnknownAction pins the fail-closed
// wiring-bug behavior (registry.Definition with Kind ==
// "federation_ban_action" but no matching HandleXxx configured) rather
// than a nil-pointer panic — mirrors federation_test.go's own
// no-nil-panic discipline for FederationDeps.
func TestExecuteFederationBan_MissingDepsIsUnknownAction(t *testing.T) {
	def := initEngineFor(t, commands.FBan)
	result, err := executor.ExecuteFederationBan(context.Background(), executor.FederationBanDeps{}, def, fbanEvent("fban", ""))
	if err == nil {
		t.Fatal("expected an error when HandleFBan is not configured")
	}
	if result.Deny != executor.DenyUnknownAction {
		t.Fatalf("result.Deny = %q, want DenyUnknownAction", result.Deny)
	}
}
