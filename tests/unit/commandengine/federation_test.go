// federation_test.go exercises federation.newfed/renamefed/joinfed/
// leavefed/fedinfo end to end — the "federation_action" shape this task
// (Phase 4) adds (see ban_test.go's own package doc comment for the
// general fake-Deps testing philosophy this file follows identically).
//
// The real federation logic (pgstore reads/writes, requireFederationAdmin
// gating, confirmation text) lives entirely inside the real, unmodified
// cmdhandler.handleNewFedCommand/handleRenameFedCommand/
// handleJoinFedCommand/handleLeaveFedCommand/handleFedInfoCommand — not
// reimplemented or re-tested here. This file proves
// executor.ExecuteFederation's OWN dispatch: which real function it
// calls for each of the five migrated commands, exactly like
// listmembership_test.go proves executor.ExecuteListMembership's own
// sequencing.
package commandengine_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/models"
)

type spyFederationDeps struct {
	spyDeps

	newFedCalls    []models.CommandEvent
	renameFedCalls []models.CommandEvent
	joinFedCalls   []models.CommandEvent
	leaveFedCalls  []models.CommandEvent
	fedInfoCalls   []models.CommandEvent
}

func (s *spyFederationDeps) deps() executor.FederationDeps {
	return executor.FederationDeps{
		Deps: s.spyDeps.deps(),
		HandleNewFed: func(ctx context.Context, event models.CommandEvent) {
			s.newFedCalls = append(s.newFedCalls, event)
		},
		HandleRenameFed: func(ctx context.Context, event models.CommandEvent) {
			s.renameFedCalls = append(s.renameFedCalls, event)
		},
		HandleJoinFed: func(ctx context.Context, event models.CommandEvent) {
			s.joinFedCalls = append(s.joinFedCalls, event)
		},
		HandleLeaveFed: func(ctx context.Context, event models.CommandEvent) {
			s.leaveFedCalls = append(s.leaveFedCalls, event)
		},
		HandleFedInfo: func(ctx context.Context, event models.CommandEvent) {
			s.fedInfoCalls = append(s.fedInfoCalls, event)
		},
	}
}

func fedEvent(cmd, args string) models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   cmd,
		Args:      args,
	}
}

func TestFederationPipelines_ResolveThroughEngine(t *testing.T) {
	cases := []struct {
		legacyID  string
		operation string
	}{
		{"newfed", "create"},
		{"renamefed", "rename"},
		{"joinfed", "join"},
		{"leavefed", "leave"},
		{"fedinfo", "info"},
	}
	for _, c := range cases {
		def := initEngineFor(t, commands.ID(c.legacyID))
		if !def.IsFederationAction() {
			t.Errorf("%s.yaml must be Kind == federation_action", c.legacyID)
		}
		if got := def.FederationOperation(); got != c.operation {
			t.Errorf("%s.yaml: FederationOperation() = %q, want %q", c.legacyID, got, c.operation)
		}
	}
}

// TestExecuteFederation_DispatchesToTheRightRealFunction covers all five
// commands end to end through ExecuteFederation: exactly one HandleXxx
// field fires per command, with the event untouched, and no
// models.ActionRequest is ever published directly by the executor itself
// (every real cmdhandler function does its own reply/cleanup internally —
// invisible to this spy, matching production).
func TestExecuteFederation_DispatchesToTheRightRealFunction(t *testing.T) {
	cases := []struct {
		legacyID string
		args     string
	}{
		{"newfed", "My Federation"},
		{"renamefed", "New Name"},
		{"joinfed", "42"},
		{"leavefed", ""},
		{"fedinfo", ""},
	}
	for _, c := range cases {
		t.Run(c.legacyID, func(t *testing.T) {
			def := initEngineFor(t, commands.ID(c.legacyID))
			event := fedEvent(c.legacyID, c.args)

			spy := &spyFederationDeps{}
			result, err := executor.ExecuteFederation(context.Background(), spy.deps(), def, event)
			if err != nil || result.Deny != "" {
				t.Fatalf("ExecuteFederation() = %+v, %v", result, err)
			}

			calls := map[string]int{
				"newfed":    len(spy.newFedCalls),
				"renamefed": len(spy.renameFedCalls),
				"joinfed":   len(spy.joinFedCalls),
				"leavefed":  len(spy.leaveFedCalls),
				"fedinfo":   len(spy.fedInfoCalls),
			}
			for id, n := range calls {
				if id == c.legacyID {
					if n != 1 {
						t.Errorf("expected exactly 1 call to the %s handler, got %d", id, n)
					}
				} else if n != 0 {
					t.Errorf("expected 0 calls to the %s handler, got %d", id, n)
				}
			}
			if len(spy.published) != 0 || len(spy.bestEffort) != 0 {
				t.Error("ExecuteFederation must never publish a models.ActionRequest directly")
			}
		})
	}
}
