package cmdhandler

import (
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
)

// TestParallelDo_RunsEveryIndexExactlyOnce is the core contract every
// caller in this package relies on: a result slice pre-sized to n comes
// back completely filled, with element i produced by fn(i) and nothing
// else. A miss (some index never run) or a double-run would silently
// corrupt a rendered picker or list page rather than fail loudly.
func TestParallelDo_RunsEveryIndexExactlyOnce(t *testing.T) {
	for _, n := range []int{0, 1, 2, 7, 8, 9, 64} {
		got := make([]int32, n)
		parallelDo(n, telegramFanoutConcurrency, func(i int) {
			atomic.AddInt32(&got[i], 1)
		})
		for i := range got {
			if got[i] != 1 {
				t.Fatalf("n=%d: index %d ran %d times, want exactly 1", n, i, got[i])
			}
		}
	}
}

// TestParallelDo_PreservesInputOrder proves the property that makes it
// safe to swap a sequential render loop for this helper: results are
// addressed by index, not by completion order, so a page's rows never
// reshuffle between renders even though the lookups finish out of order.
// The delays are inverted (index 0 slowest) so a completion-order
// implementation would fail this deterministically.
func TestParallelDo_PreservesInputOrder(t *testing.T) {
	const n = 8
	out := make([]int, n)
	parallelDo(n, n, func(i int) {
		time.Sleep(time.Duration(n-i) * time.Millisecond)
		out[i] = i * 10
	})
	for i := range n {
		if out[i] != i*10 {
			t.Fatalf("out[%d] = %d, want %d — results are not indexed by input position", i, out[i], i*10)
		}
	}
}

// TestParallelDo_RespectsConcurrencyLimit guards the reason the limit
// exists at all: these fan-outs can span every group in the fleet, and
// Telegram answers a few hundred simultaneous calls on one token with
// 429s. An unbounded implementation would turn a slow render into a
// broken one.
func TestParallelDo_RespectsConcurrencyLimit(t *testing.T) {
	const (
		n     = 40
		limit = 4
	)
	var mu sync.Mutex
	inFlight, peak := 0, 0

	parallelDo(n, limit, func(int) {
		mu.Lock()
		inFlight++
		if inFlight > peak {
			peak = inFlight
		}
		mu.Unlock()

		time.Sleep(time.Millisecond)

		mu.Lock()
		inFlight--
		mu.Unlock()
	})

	if peak > limit {
		t.Fatalf("peak concurrency was %d, want at most %d", peak, limit)
	}
}

// TestParallelDo_IsActuallyConcurrent is the whole point of the helper:
// n blocking calls must cost roughly one call's wall clock, not n of
// them. Without this, the CMD_ACK_WAIT breach that motivated parallel.go
// would silently come back if someone rewrote parallelDo as a plain loop.
func TestParallelDo_IsActuallyConcurrent(t *testing.T) {
	const (
		n    = 8
		unit = 30 * time.Millisecond
	)
	start := time.Now()
	parallelDo(n, n, func(int) { time.Sleep(unit) })
	elapsed := time.Since(start)

	// A sequential implementation costs n*unit (240ms). Half of that is a
	// wide margin that still fails a sequential regression outright, while
	// staying immune to scheduler noise on a loaded CI box.
	if elapsed > (n*unit)/2 {
		t.Fatalf("parallelDo took %v for %d × %v of work — that is sequential, not concurrent", elapsed, n, unit)
	}
}

// TestParallelDo_WaitsForEveryGoroutine proves parallelDo is a barrier,
// not a fire-and-forget: callers read the result slice immediately after
// it returns, so an early return would be a data race and a half-rendered
// page. Run under -race this also proves the slice hand-off is safe.
func TestParallelDo_WaitsForEveryGoroutine(t *testing.T) {
	const n = 32
	done := make([]bool, n)
	parallelDo(n, telegramFanoutConcurrency, func(i int) {
		time.Sleep(time.Millisecond)
		done[i] = true
	})
	for i, d := range done {
		if !d {
			t.Fatalf("parallelDo returned before index %d finished", i)
		}
	}
}

// TestUserLabels_FallsBackToIDForEveryEntry pins the behavior-preservation
// half of the refactor: with no Telegram token and no Redis wired,
// userLabel returns the bare numeric id, and the batched userLabels must
// return exactly that for every element, in order — same degradation the
// one-at-a-time loops had.
func TestUserLabels_FallsBackToIDForEveryEntry(t *testing.T) {
	h := &Handler{}
	ids := []int64{5, 11, 900123}

	// groupID 0 is userLabel's own "no group context, don't look anything
	// up" case — the deterministic path that needs no live dependencies.
	got := h.userLabels(t.Context(), 0, ids)

	want := []string{"5", "11", "900123"}
	if len(got) != len(want) {
		t.Fatalf("got %d labels, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("label %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestUserLabels_EmptyInput covers the n == 0 short circuit at the call
// sites that pass a possibly-empty list (an empty mute list, a federation
// with no admins) — it must return an empty, non-panicking slice.
func TestUserLabels_EmptyInput(t *testing.T) {
	h := &Handler{}
	if got := h.userLabels(t.Context(), 0, nil); len(got) != 0 {
		t.Fatalf("got %d labels for an empty input, want 0", len(got))
	}
}

// TestRenderPVPicker_KeepsGroupOrderAndTruncationLimit is the end-to-end
// regression for converting the group pickers from a row-by-row loop of
// live getChatTitle calls to one concurrent labels pass
// (superAdminGroupRows). Two things had to survive that change and are
// pinned here: rows stay in the caller's group order (a picker that
// reshuffled per render would be its own bug, and results indexed by
// completion order would do exactly that), and the page is still cut at
// pvGroupPickerLimit — which now happens BEFORE the lookups rather than
// via a break inside the render loop, so the trimmed-off groups cost no
// Telegram calls at all.
//
// With no bot token every title lookup fails, exercising the same
// numeric-id fallback the old loop had; the assertion is on CallbackData,
// which carries the group id regardless of how the label resolved.
func TestRenderPVPicker_KeepsGroupOrderAndTruncationLimit(t *testing.T) {
	h := &Handler{}

	groupIDs := make([]int64, pvGroupPickerLimit+5)
	for i := range groupIDs {
		groupIDs[i] = int64(-1000 - i)
	}

	_, markup := h.renderPVPicker(t.Context(), locale.DefaultLang, groupIDs)

	var kb inlineKeyboard
	if err := json.Unmarshal([]byte(markup), &kb); err != nil {
		t.Fatalf("picker markup is not valid keyboard JSON: %v", err)
	}
	if len(kb.InlineKeyboard) != pvGroupPickerLimit {
		t.Fatalf("picker rendered %d rows, want exactly pvGroupPickerLimit (%d)", len(kb.InlineKeyboard), pvGroupPickerLimit)
	}
	for i, row := range kb.InlineKeyboard {
		if len(row) != 1 {
			t.Fatalf("row %d has %d buttons, want 1", i, len(row))
		}
		want := fmt.Sprintf("%s%d:home", panelCallbackPrefixPV, groupIDs[i])
		if row[0].CallbackData != want {
			t.Fatalf("row %d targets %q, want %q — rows are not in input order", i, row[0].CallbackData, want)
		}
	}
}

// TestSuperAdminGroupRows_MatchesSuperAdminGroupRowOneByOne proves the
// batched form is a drop-in for the single-row helper it replaced at every
// call site: same button text, same callback route, same order. If the two
// ever diverge, the pickers silently change what they render.
func TestSuperAdminGroupRows_MatchesSuperAdminGroupRowOneByOne(t *testing.T) {
	h := &Handler{}
	ids := []int64{-100, -200, -300, -400}

	batched := h.superAdminGroupRows(t.Context(), locale.DefaultLang, ids)
	if len(batched) != len(ids) {
		t.Fatalf("got %d rows, want %d", len(batched), len(ids))
	}
	for i, id := range ids {
		want := h.superAdminGroupRow(t.Context(), locale.DefaultLang, id)
		if len(batched[i]) != len(want) {
			t.Fatalf("row %d has %d buttons, want %d", i, len(batched[i]), len(want))
		}
		if batched[i][0] != want[0] {
			t.Fatalf("row %d = %+v, want %+v", i, batched[i][0], want[0])
		}
	}
}
