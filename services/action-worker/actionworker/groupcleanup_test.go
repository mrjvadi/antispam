package actionworker

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestDecideGroupCleanupRange_UnknownBoundaryDeletesNothing is this
// feature's single most important regression test (explicitly required):
// a boundary of 0 (or negative — never persisted by this codebase, but
// treated the same defensively) must ALWAYS result in "record a baseline,
// delete nothing," regardless of how large topID is. This is what makes
// it safe for a brand-new slot's first fire to never wipe a group's
// pre-existing history.
func TestDecideGroupCleanupRange_UnknownBoundaryDeletesNothing(t *testing.T) {
	for _, topID := range []int64{1, 100, 999999999} {
		d := decideGroupCleanupRange(0, topID)
		if !d.bootstrap {
			t.Fatalf("boundary=0 topID=%d: expected bootstrap=true, got %+v", topID, d)
		}
		if d.shouldDelete {
			t.Fatalf("boundary=0 topID=%d: expected shouldDelete=false, got %+v", topID, d)
		}

		d = decideGroupCleanupRange(-5, topID)
		if !d.bootstrap || d.shouldDelete {
			t.Fatalf("negative boundary topID=%d: expected bootstrap-only, got %+v", topID, d)
		}
	}
}

func TestDecideGroupCleanupRange_NothingNewSinceLastRun(t *testing.T) {
	for _, topID := range []int64{100, 99, 1} {
		d := decideGroupCleanupRange(100, topID)
		if d.bootstrap || d.shouldDelete || d.rangeExceedsCap {
			t.Fatalf("boundary=100 topID=%d: expected a pure no-op, got %+v", topID, d)
		}
	}
}

func TestDecideGroupCleanupRange_NormalRangeDeletesExactlyBoundaryPlusOneToTop(t *testing.T) {
	d := decideGroupCleanupRange(100, 150)
	if !d.shouldDelete || d.bootstrap || d.rangeExceedsCap {
		t.Fatalf("expected a normal deletable range, got %+v", d)
	}
	if d.start != 101 || d.end != 150 {
		t.Fatalf("expected range [101,150], got [%d,%d]", d.start, d.end)
	}
}

func TestDecideGroupCleanupRange_ExceedsSafetyCapSkipsWithoutDeleting(t *testing.T) {
	d := decideGroupCleanupRange(1, 1+maxGroupCleanupRange+1)
	if d.shouldDelete {
		t.Fatalf("expected the safety cap to block deletion, got %+v", d)
	}
	if d.bootstrap {
		t.Fatalf("a known boundary must never be treated as a bootstrap case, got %+v", d)
	}
	if !d.rangeExceedsCap {
		t.Fatalf("expected rangeExceedsCap=true, got %+v", d)
	}

	// Exactly at the cap must still be allowed (boundary condition).
	d = decideGroupCleanupRange(1, 1+maxGroupCleanupRange)
	if !d.shouldDelete || d.rangeExceedsCap {
		t.Fatalf("expected a range exactly at the cap to be allowed, got %+v", d)
	}
}

// TestGroupCleanupTaskMatchesSettings mirrors
// TestNightModeTaskMatchesCurrentSchedule (nightmode_test.go) exactly, for
// the analogous per-slot staleness check.
func TestGroupCleanupTaskMatchesSettings(t *testing.T) {
	current := models.GroupCleanupTask{GroupID: 1, Hour: 4, Timezone: "Asia/Tehran"}
	if !groupCleanupTaskMatchesSettings(current, []int{4, 12}, "Asia/Tehran") {
		t.Fatal("current task was treated as stale")
	}

	// Slot removed since this was scheduled.
	if groupCleanupTaskMatchesSettings(current, []int{12}, "Asia/Tehran") {
		t.Fatal("removed slot's task incorrectly matched — chain should stop")
	}
	// Zero slots configured at all — the "never fires" default state.
	if groupCleanupTaskMatchesSettings(current, nil, "Asia/Tehran") {
		t.Fatal("empty slot list incorrectly matched")
	}
	// Timezone changed since this was scheduled.
	if groupCleanupTaskMatchesSettings(current, []int{4, 12}, "UTC") {
		t.Fatal("stale timezone incorrectly matched")
	}
}

// TestGroupCleanupZeroSlotsNeverMatches is the explicit "zero slots means
// never fires" regression: even a task somehow scheduled for a group with
// no configured slots at all never matches, so handleGroupCleanupTask's
// own reschedule-if-matches guard means such a task is a dead end, not a
// perpetual chain against an unconfigured group.
func TestGroupCleanupZeroSlotsNeverMatches(t *testing.T) {
	task := models.GroupCleanupTask{GroupID: 42, Hour: 4, Timezone: "UTC"}
	if groupCleanupTaskMatchesSettings(task, []int{}, "UTC") {
		t.Fatal("a group with zero configured slots must never match a pending task")
	}
}
