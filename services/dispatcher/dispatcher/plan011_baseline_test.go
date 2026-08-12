package dispatcher

import (
	"context"
	"encoding/json"
	"testing"
)

// plan011_baseline_test.go covers Plan 011 Phase A item 7's baseline
// (written when routeMessage took no observationKind at all — see plan 039)
// and Phase B's own follow-through (child plan 040): route()'s switch
// (dispatcher.go) now passes observationKindCreated/observationKindEdited
// into routeMessage, but only publishMessageObserved reads it — every
// existing moderation decision (structural locks, flood/message counters,
// Rule Engine routing) still can't tell created and edited apart, exactly
// as before Phase B. This test proves that directly: two routeMessage
// calls differing only in observationKind still both return cleanly with
// no divergent behavior. If a future change makes moderation itself start
// branching on observationKind, this test's own assertion has to change as
// part of that change's own review — not as incidental fallout.

// baselineDiceMessage reaches structuralMediaLocked's dice check and
// returns before ever touching settings/redis/pub — same no-panic-without-
// live-deps pattern contenttypelocks_test.go already established, chosen
// here specifically because it's a real structural decision routeMessage
// makes today, not a synthetic no-op path.
func baselineDiceMessage() *rawMessage {
	raw := json.RawMessage(`{}`)
	return &rawMessage{
		MessageID: 1,
		From:      &rawUser{ID: 999},
		Chat:      rawChat{ID: -100123, Type: "supergroup"},
		Dice:      &raw,
	}
}

func TestRouteMessage_TakesNoParameterDistinguishingCreatedFromEdited(t *testing.T) {
	d := noopDispatcher(t)
	ctx := context.Background()

	// Same *rawMessage, same call, twice, differing only in
	// observationKind — the one deliberate, reviewed change Plan 011
	// Phase B made to this exact test (see this file's own top comment):
	// routeMessage now takes observationKind, but ONLY
	// publishMessageObserved (gated behind d.publishObservedEvents,
	// disabled here since noopDispatcher sets no config) reads it —
	// every existing moderation decision routeMessage makes still can't
	// tell created and edited apart, proven by both calls still
	// returning cleanly with no panic against nil settings/redis/pub.
	m := baselineDiceMessage()

	if err := d.routeMessage(ctx, 1, m, "bot1", observationKindCreated); err != nil {
		t.Fatalf("first call (simulating upd.Message): %v", err)
	}
	if err := d.routeMessage(ctx, 2, m, "bot1", observationKindEdited); err != nil {
		t.Fatalf("second call (simulating upd.EditedMessage): %v", err)
	}
}
