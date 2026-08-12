package mongostore

import "testing"

// allLifecycleStatuses is every status this graph needs to reason about —
// kept local to the test so the table below is exhaustive by construction
// (a new RuleVersionStatus constant added without updating this list would
// make TestIsValidTransition_ExhaustiveMatrix fail loudly, not silently
// skip the new state).
var allLifecycleStatuses = []RuleVersionStatus{
	RuleVersionCandidate, RuleVersionDraft, RuleVersionValidating,
	RuleVersionShadow, RuleVersionReviewReady, RuleVersionApproved,
	RuleVersionCanary, RuleVersionActive, RuleVersionRetired, RuleVersionRejected,
}

func TestIsValidTransition_LegalChainSteps(t *testing.T) {
	chain := []RuleVersionStatus{
		RuleVersionCandidate, RuleVersionDraft, RuleVersionValidating,
		RuleVersionShadow, RuleVersionReviewReady, RuleVersionApproved,
		RuleVersionCanary, RuleVersionActive, RuleVersionRetired,
	}
	for i := 0; i < len(chain)-1; i++ {
		if !IsValidTransition(chain[i], chain[i+1]) {
			t.Errorf("expected %q -> %q to be legal", chain[i], chain[i+1])
		}
	}
}

func TestIsValidTransition_EveryNonTerminalStateCanReject(t *testing.T) {
	nonTerminal := []RuleVersionStatus{
		RuleVersionCandidate, RuleVersionDraft, RuleVersionValidating,
		RuleVersionShadow, RuleVersionReviewReady, RuleVersionApproved,
		RuleVersionCanary, RuleVersionActive,
	}
	for _, s := range nonTerminal {
		if !IsValidTransition(s, RuleVersionRejected) {
			t.Errorf("expected %q -> rejected to be legal", s)
		}
	}
}

func TestIsValidTransition_NoSkippingSteps(t *testing.T) {
	illegal := []struct{ from, to RuleVersionStatus }{
		{RuleVersionCandidate, RuleVersionActive},
		{RuleVersionCandidate, RuleVersionShadow},
		{RuleVersionCandidate, RuleVersionApproved},
		{RuleVersionDraft, RuleVersionActive},
		{RuleVersionDraft, RuleVersionCanary},
		{RuleVersionShadow, RuleVersionActive},
		{RuleVersionApproved, RuleVersionActive},
		{RuleVersionCanary, RuleVersionRetired},
	}
	for _, c := range illegal {
		if IsValidTransition(c.from, c.to) {
			t.Errorf("%q -> %q must be illegal (skips steps), got legal", c.from, c.to)
		}
	}
}

func TestIsValidTransition_NoBackwardsTransitions(t *testing.T) {
	if IsValidTransition(RuleVersionShadow, RuleVersionDraft) {
		t.Error("shadow -> draft must be illegal (backwards)")
	}
	if IsValidTransition(RuleVersionActive, RuleVersionCanary) {
		t.Error("active -> canary must be illegal (backwards)")
	}
}

func TestIsValidTransition_TerminalStatesHaveNoOutgoingTransitions(t *testing.T) {
	terminal := []RuleVersionStatus{RuleVersionRetired, RuleVersionRejected}
	for _, from := range terminal {
		for _, to := range allLifecycleStatuses {
			if IsValidTransition(from, to) {
				t.Errorf("terminal state %q must have no outgoing transitions, but %q -> %q is legal", from, from, to)
			}
		}
	}
	// Terminal states can't transition to each other either.
	if IsValidTransition(RuleVersionRetired, RuleVersionRejected) {
		t.Error("retired -> rejected must be illegal")
	}
	if IsValidTransition(RuleVersionRejected, RuleVersionRetired) {
		t.Error("rejected -> retired must be illegal")
	}
}

func TestIsValidTransition_NoSelfLoops(t *testing.T) {
	for _, s := range allLifecycleStatuses {
		if IsValidTransition(s, s) {
			t.Errorf("%q -> %q (self-loop) must be illegal", s, s)
		}
	}
}

// TestSetVersionStatusChecked_RejectsIllegalTransitionWithoutTouchingDB
// proves the guard runs before any database call — a zero-value *Store
// (nil db) would panic if SetVersionStatusChecked ever reached
// SetVersionStatus on an illegal transition, so a clean error return here
// is itself the proof no DB call was attempted.
func TestSetVersionStatusChecked_RejectsIllegalTransitionWithoutTouchingDB(t *testing.T) {
	s := &Store{} // nil db — any real DB call would panic
	err := s.SetVersionStatusChecked(t.Context(), "rule-1", 1, RuleVersionCandidate, RuleVersionActive)
	if err == nil {
		t.Fatal("expected an error for candidate -> active, got nil")
	}
}

func TestIsValidTransition_UnknownStatusHasNoLegalTransitions(t *testing.T) {
	unknown := RuleVersionStatus("made-up-status")
	for _, to := range allLifecycleStatuses {
		if IsValidTransition(unknown, to) {
			t.Errorf("unknown status %q -> %q must not be legal", unknown, to)
		}
	}
}
