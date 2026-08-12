package scheduler

import (
	"testing"
	"time"
)

func TestBackoffDuration_DoublesUpToCap(t *testing.T) {
	base := 5 * time.Second
	cap := 5 * time.Minute

	cases := []struct {
		attempts int
		want     time.Duration
	}{
		{attempts: 1, want: 5 * time.Second},
		{attempts: 2, want: 10 * time.Second},
		{attempts: 3, want: 20 * time.Second},
		{attempts: 4, want: 40 * time.Second},
		{attempts: 5, want: 80 * time.Second},
		{attempts: 6, want: 160 * time.Second},
		{attempts: 7, want: 300 * time.Second}, // capped: 320s -> 300s
		{attempts: 20, want: 300 * time.Second},
	}

	for _, c := range cases {
		// Run many samples since jitter is randomized — every sample must
		// stay within +/-20% of the un-jittered value.
		for range 200 {
			got := backoffDuration(c.attempts, base, cap)
			lo := c.want - c.want/5
			hi := c.want + c.want/5
			if got < lo || got > hi {
				t.Fatalf("attempts=%d: backoffDuration=%v, want in [%v, %v]", c.attempts, got, lo, hi)
			}
		}
	}
}

func TestBackoffDuration_AttemptsBelowOneClampedToOne(t *testing.T) {
	base := 5 * time.Second
	cap := 5 * time.Minute
	for _, attempts := range []int{0, -1, -100} {
		got := backoffDuration(attempts, base, cap)
		lo := base - base/5
		hi := base + base/5
		if got < lo || got > hi {
			t.Fatalf("attempts=%d: backoffDuration=%v, want in [%v, %v] (same as attempts=1)", attempts, got, lo, hi)
		}
	}
}

func TestBackoffDuration_NeverNegative(t *testing.T) {
	base := 1 * time.Second
	cap := 1 * time.Second
	for range 500 {
		if got := backoffDuration(1, base, cap); got < 0 {
			t.Fatalf("backoffDuration returned negative duration: %v", got)
		}
	}
}

func TestBackoffDuration_NeverExceedsCapPlusJitter(t *testing.T) {
	base := 5 * time.Second
	cap := 5 * time.Minute
	maxAllowed := cap + cap/5
	for range 500 {
		got := backoffDuration(50, base, cap)
		if got > maxAllowed {
			t.Fatalf("backoffDuration=%v exceeds cap+jitter=%v", got, maxAllowed)
		}
	}
}
