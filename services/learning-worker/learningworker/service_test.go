package learningworker

import "testing"

// TestDomainConfidence_NeverClaimsCertaintyAtTheFloor pins prog.md
// §32.5's core discipline ("One admin action must not create a permanent
// rule"): a domain seen exactly the minimum number of times must be
// reported as roughly a coin flip, not as a confident verdict, because
// that is all the evidence supports.
func TestDomainConfidence_NeverClaimsCertaintyAtTheFloor(t *testing.T) {
	if got := domainConfidence(5, 5); got != 0.5 {
		t.Errorf("domainConfidence at exactly the floor = %.3f, want 0.5", got)
	}
}

// TestDomainConfidence_RisesWithEvidenceButNeverReachesOne — more
// sightings mean more confidence, but the curve is asymptotic: the
// recommendation never presents itself as certain, however much evidence
// accumulates.
func TestDomainConfidence_RisesWithEvidenceButNeverReachesOne(t *testing.T) {
	prev := 0.0
	for _, hits := range []int{5, 10, 50, 500, 5000} {
		got := domainConfidence(hits, 5)
		if got <= prev {
			t.Errorf("confidence at %d hits (%.4f) did not rise above the previous %.4f", hits, got, prev)
		}
		if got >= 1 {
			t.Errorf("confidence at %d hits = %.4f, must never reach certainty", hits, got)
		}
		prev = got
	}
}

// TestDomainConfidence_ZeroFloorDoesNotDivideByZero guards the config
// edge where an operator sets LEARNING_MIN_DOMAIN_HITS to 0.
func TestDomainConfidence_ZeroFloorDoesNotDivideByZero(t *testing.T) {
	if got := domainConfidence(3, 0); got <= 0 || got >= 1 {
		t.Errorf("domainConfidence(3, 0) = %.3f, want a sane 0..1 value", got)
	}
}

// TestLoadConfig_DefaultsSatisfyProgMdGates checks that the shipped
// defaults actually implement §32.5's required gates rather than leaving
// them at permissive zero values.
func TestLoadConfig_DefaultsSatisfyProgMdGates(t *testing.T) {
	cfg := LoadConfig()
	if cfg.MinSamples < 2 {
		t.Errorf("MinSamples = %d — §32.5 requires a real minimum sample size", cfg.MinSamples)
	}
	if cfg.MinConfidence <= 0.5 || cfg.MinConfidence > 1 {
		t.Errorf("MinConfidence = %.2f, want a meaningful threshold above a coin flip", cfg.MinConfidence)
	}
	if cfg.WindowDays <= 0 {
		t.Errorf("WindowDays = %d — §32.5 requires a bounded time window", cfg.WindowDays)
	}
	if cfg.ReversalWindow <= 0 {
		t.Error("ReversalWindow must be positive, or every later unban would count as a reversal")
	}
}
