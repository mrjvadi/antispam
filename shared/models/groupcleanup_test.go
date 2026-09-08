package models

import (
	"testing"
	"time"
)

// TestNextDailyHourOccurrence_TodayVsTomorrow mirrors
// NextNightModeTransition's own same-day/next-day split, for the simpler
// single-hour-per-day case پاکسازی گروه uses.
func TestNextDailyHourOccurrence_TodayVsTomorrow(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}

	// 03:00 local, hour=8 hasn't happened yet today.
	now := time.Date(2026, 9, 3, 3, 0, 0, 0, loc)
	got := NextDailyHourOccurrence(now, 8, "Asia/Tehran")
	want := time.Date(2026, 9, 3, 8, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("expected today's occurrence %v, got %v", want, got)
	}

	// 09:00 local, hour=8 already passed today — next occurrence is tomorrow.
	now = time.Date(2026, 9, 3, 9, 0, 0, 0, loc)
	got = NextDailyHourOccurrence(now, 8, "Asia/Tehran")
	want = time.Date(2026, 9, 4, 8, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("expected tomorrow's occurrence %v, got %v", want, got)
	}

	// Exactly at the hour — treated as "already happened" (>= boundary),
	// same convention NextNightModeTransition's own local.Before checks use.
	now = time.Date(2026, 9, 3, 8, 0, 0, 0, loc)
	got = NextDailyHourOccurrence(now, 8, "Asia/Tehran")
	want = time.Date(2026, 9, 4, 8, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("expected next-day occurrence exactly at the hour %v, got %v", want, got)
	}
}

// TestNextDailyHourOccurrence_RespectsTimezone confirms a group's
// configured IANA timezone actually changes the computed UTC instant, not
// just the label — the same property NextNightModeTransition is already
// trusted for.
func TestNextDailyHourOccurrence_RespectsTimezone(t *testing.T) {
	now := time.Date(2026, 9, 3, 0, 0, 0, 0, time.UTC)

	tehran := NextDailyHourOccurrence(now, 8, "Asia/Tehran")
	utc := NextDailyHourOccurrence(now, 8, "UTC")

	if tehran.Equal(utc) {
		t.Fatalf("expected different instants for different timezones, got the same: %v", tehran)
	}
	if !tehran.UTC().Equal(utc.UTC().Add(-210 * time.Minute)) {
		t.Fatalf("Asia/Tehran (UTC+3:30) offset not applied correctly: tehran=%v utc=%v", tehran.UTC(), utc.UTC())
	}
}

// TestNextDailyHourOccurrence_UnknownTimezoneFallsBackToUTC mirrors
// NextNightModeTransition's own "err or nil loc -> UTC" fallback.
func TestNextDailyHourOccurrence_UnknownTimezoneFallsBackToUTC(t *testing.T) {
	now := time.Date(2026, 9, 3, 0, 0, 0, 0, time.UTC)
	got := NextDailyHourOccurrence(now, 8, "Not/A_Real_Zone")
	want := NextDailyHourOccurrence(now, 8, "UTC")
	if !got.Equal(want) {
		t.Fatalf("expected UTC fallback %v, got %v", want, got)
	}
}
