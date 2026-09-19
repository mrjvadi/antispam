package models_test

import (
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/models"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("LoadLocation(%q): %v", name, err)
	}
	return loc
}

func TestNextNightModeTransition_SameDayWindow(t *testing.T) {
	loc := mustLoc(t, "UTC")
	// window 9-17, currently 8:00 -> next transition is today's lock at 9:00.
	now := time.Date(2026, 1, 5, 8, 0, 0, 0, loc)
	at, shouldLock := models.NextNightModeTransition(now, 9, 17, "UTC")
	if !shouldLock || at.Hour() != 9 || at.Day() != 5 {
		t.Fatalf("got at=%v shouldLock=%v, want 9:00 lock", at, shouldLock)
	}

	// currently 12:00, inside window -> next transition is reopen at 17:00.
	now = time.Date(2026, 1, 5, 12, 0, 0, 0, loc)
	at, shouldLock = models.NextNightModeTransition(now, 9, 17, "UTC")
	if shouldLock || at.Hour() != 17 || at.Day() != 5 {
		t.Fatalf("got at=%v shouldLock=%v, want 17:00 reopen", at, shouldLock)
	}

	// currently 20:00, past window -> next transition is tomorrow's lock at 9:00.
	now = time.Date(2026, 1, 5, 20, 0, 0, 0, loc)
	at, shouldLock = models.NextNightModeTransition(now, 9, 17, "UTC")
	if !shouldLock || at.Hour() != 9 || at.Day() != 6 {
		t.Fatalf("got at=%v shouldLock=%v, want tomorrow 9:00 lock", at, shouldLock)
	}
}

func TestNextNightModeTransition_WrapsPastMidnight(t *testing.T) {
	loc := mustLoc(t, "UTC")
	// window 23-7 (locked overnight). At 20:00, lock hasn't started yet.
	now := time.Date(2026, 1, 5, 20, 0, 0, 0, loc)
	at, shouldLock := models.NextNightModeTransition(now, 23, 7, "UTC")
	if !shouldLock || at.Hour() != 23 || at.Day() != 5 {
		t.Fatalf("got at=%v shouldLock=%v, want today 23:00 lock", at, shouldLock)
	}

	// At 2:00 (already inside the overnight window), next transition is
	// reopen at 7:00 the same calendar morning.
	now = time.Date(2026, 1, 6, 2, 0, 0, 0, loc)
	at, shouldLock = models.NextNightModeTransition(now, 23, 7, "UTC")
	if shouldLock || at.Hour() != 7 || at.Day() != 6 {
		t.Fatalf("got at=%v shouldLock=%v, want 7:00 reopen same day", at, shouldLock)
	}

	// At 23:30 (already inside tonight's window, past today's lock time),
	// next transition is tomorrow morning's reopen.
	now = time.Date(2026, 1, 6, 23, 30, 0, 0, loc)
	at, shouldLock = models.NextNightModeTransition(now, 23, 7, "UTC")
	if shouldLock || at.Hour() != 7 || at.Day() != 7 {
		t.Fatalf("got at=%v shouldLock=%v, want tomorrow 7:00 reopen", at, shouldLock)
	}
}

func TestNextNightModeTransition_InvalidTimezoneFallsBackToUTC(t *testing.T) {
	now := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	at, shouldLock := models.NextNightModeTransition(now, 9, 17, "Not/A/Real/Zone")
	if !shouldLock || at.Hour() != 9 {
		t.Fatalf("got at=%v shouldLock=%v, want UTC fallback 9:00 lock", at, shouldLock)
	}
}
