package giservice

import (
	"testing"
	"time"
)

func TestWindowBucket_SameBucketForTimesWithinTheSameWindow(t *testing.T) {
	size := 10 * time.Minute
	t1 := time.Date(2026, 8, 8, 14, 10, 0, 0, time.UTC)
	t2 := time.Date(2026, 8, 8, 14, 19, 59, 0, time.UTC)

	if got1, got2 := windowBucket(t1, size), windowBucket(t2, size); got1 != got2 {
		t.Errorf("windowBucket(%v) = %q, windowBucket(%v) = %q, want equal (same 10m window)", t1, got1, t2, got2)
	}
}

func TestWindowBucket_DifferentBucketAcrossAWindowBoundary(t *testing.T) {
	size := 10 * time.Minute
	before := time.Date(2026, 8, 8, 14, 19, 59, 0, time.UTC)
	after := time.Date(2026, 8, 8, 14, 20, 0, 0, time.UTC)

	if got := windowBucket(before, size); got == windowBucket(after, size) {
		t.Errorf("windowBucket(%v) = %q, want different from windowBucket(%v) (crosses a 10m boundary)", before, got, after)
	}
}

func TestWindowBucket_IsUTCNormalized(t *testing.T) {
	size := 10 * time.Minute
	loc := time.FixedZone("UTC+3:30", int((3*time.Hour + 30*time.Minute).Seconds()))
	local := time.Date(2026, 8, 8, 17, 40, 0, 0, loc) // == 14:10 UTC
	utc := time.Date(2026, 8, 8, 14, 10, 0, 0, time.UTC)

	if got1, got2 := windowBucket(local, size), windowBucket(utc, size); got1 != got2 {
		t.Errorf("windowBucket(local %v) = %q, windowBucket(utc %v) = %q, want equal after UTC normalization", local, got1, utc, got2)
	}
}

func TestWindowBucket_ZeroOrNegativeSizeFallsBackToDefault(t *testing.T) {
	tm := time.Date(2026, 8, 8, 14, 10, 0, 0, time.UTC)
	want := windowBucket(tm, 10*time.Minute)

	for _, size := range []time.Duration{0, -time.Minute} {
		if got := windowBucket(tm, size); got != want {
			t.Errorf("windowBucket(size=%v) = %q, want %q (fallback to 10m default)", size, got, want)
		}
	}
}

func TestWindowBucket_DifferentSizesProduceDifferentGranularity(t *testing.T) {
	tm := time.Date(2026, 8, 8, 14, 15, 0, 0, time.UTC)
	got10m := windowBucket(tm, 10*time.Minute)
	got1h := windowBucket(tm, time.Hour)
	if got10m == got1h {
		t.Errorf("10m bucket (%q) and 1h bucket (%q) unexpectedly equal for %v", got10m, got1h, tm)
	}
}
