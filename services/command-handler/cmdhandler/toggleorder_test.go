package cmdhandler

import (
	"testing"
)

// toggleorder_test.go covers usage-based ordering of the panel
// (2026-08-22): most-pressed toggles first, everything else in catalogue
// order behind them.

func keysOf(ts []panelToggle) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.Key
	}
	return out
}

// reorder mirrors orderedToggles' pure part, so the ranking logic can be
// tested without a live Redis. The Handler method is a thin wrapper around
// exactly this plus a fail-open read.
func reorder(toggles []panelToggle, ranked []string) []panelToggle {
	rank := make(map[string]int, len(ranked))
	for i, k := range ranked {
		rank[k] = i
	}
	out := make([]panelToggle, 0, len(toggles))
	for _, key := range ranked {
		for _, t := range toggles {
			if t.Key == key {
				out = append(out, t)
				break
			}
		}
	}
	for _, t := range toggles {
		if _, ok := rank[t.Key]; !ok {
			out = append(out, t)
		}
	}
	return out
}

func sample() []panelToggle {
	return []panelToggle{{Key: "a"}, {Key: "b"}, {Key: "c"}, {Key: "d"}}
}

// TestRankedTogglesComeFirst is the request itself.
func TestRankedTogglesComeFirst(t *testing.T) {
	got := keysOf(reorder(sample(), []string{"c", "a"}))
	want := []string{"c", "a", "b", "d"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

// TestUnrankedKeepCatalogueOrder — an admin who has learned where something
// sits must not find it moved because an unrelated button was pressed.
func TestUnrankedKeepCatalogueOrder(t *testing.T) {
	got := keysOf(reorder(sample(), []string{"d"}))
	want := []string{"d", "a", "b", "c"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

// TestOrderingNeverAddsOrDropsToggles is the invariant that matters most:
// ordering is a view concern, so the set must be identical.
func TestOrderingNeverAddsOrDropsToggles(t *testing.T) {
	for _, ranked := range [][]string{
		nil,
		{"a"},
		{"d", "c", "b", "a"},
		{"zzz-not-a-real-toggle", "b"}, // a stale key from an older release
	} {
		got := reorder(sample(), ranked)
		if len(got) != len(sample()) {
			t.Errorf("ranked=%v produced %d toggles, want %d: %v",
				ranked, len(got), len(sample()), keysOf(got))
			continue
		}
		seen := map[string]int{}
		for _, k := range keysOf(got) {
			seen[k]++
		}
		for _, t0 := range sample() {
			if seen[t0.Key] != 1 {
				t.Errorf("ranked=%v: toggle %q appears %d times, want exactly 1",
					ranked, t0.Key, seen[t0.Key])
			}
		}
	}
}

// TestPageOfMatchesRenderedOrder is the subtle one. After a toggle press the
// panel re-renders "the page we were on" — if that page were computed from
// the static catalogue while the keyboard is drawn from the reordered list,
// pressing a button would jump the admin to a different page. Both must read
// the same slice.
func TestPageOfMatchesRenderedOrder(t *testing.T) {
	ordered := reorder(lockToggles, []string{"profanity", "link"})
	for i, tg := range ordered {
		wantPage := i / panelTogglePageSize
		if got := toggleSectionPageOf(ordered, tg.Key); got != wantPage {
			t.Errorf("%q is at index %d (page %d) but toggleSectionPageOf says %d",
				tg.Key, i, wantPage, got)
		}
	}
	// The two promoted toggles must now be on the first page.
	if toggleSectionPageOf(ordered, "profanity") != 0 {
		t.Error("a most-pressed toggle did not reach the first page")
	}
}

// TestPageIsTwelveRows pins the requested shape: twelve rows of two.
func TestPageIsTwelveRows(t *testing.T) {
	if panelToggleRowsPerPage != 12 {
		t.Errorf("panelToggleRowsPerPage = %d, want 12", panelToggleRowsPerPage)
	}
	if panelTogglePageSize != panelToggleRowsPerPage*panelToggleButtonsPerRow {
		t.Errorf("page size %d does not equal %d rows x %d per row",
			panelTogglePageSize, panelToggleRowsPerPage, panelToggleButtonsPerRow)
	}
}
