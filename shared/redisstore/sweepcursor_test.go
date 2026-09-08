package redisstore

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestGetAndAdvanceCursor_AdvancesAndWraps covers the basic single-caller
// rotation: repeated calls against the same key advance by one each time and
// wrap around cleanly once the group count boundary is crossed.
func TestGetAndAdvanceCursor_AdvancesAndWraps(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	key := fmt.Sprintf("test:cursor:%d", time.Now().UnixNano())

	const groupCount = 3
	want := []int64{0, 1, 2, 0, 1, 2, 0}
	for i, w := range want {
		got, err := s.GetAndAdvanceCursor(ctx, key, groupCount)
		if err != nil {
			t.Fatalf("call %d: GetAndAdvanceCursor: %v", i, err)
		}
		if got != w {
			t.Fatalf("call %d: got position %d, want %d", i, got, w)
		}
	}
}

// TestGetAndAdvanceCursor_TwoIndependentCallersShareOneRotation simulates two
// separate action-worker instances — each with no shared local state at all,
// only the same Redis — by using two independent *Store handles pointed at
// the same Redis address. If the position lived in-process (the bug this
// fix removes), each "instance" would restart its own count from 0 and the
// two would-be independent sequences would collide/overlap. Backed by real
// Redis, the sequence must instead be strictly advancing and evenly cover
// every position, regardless of which "instance" happens to make each call.
func TestGetAndAdvanceCursor_TwoIndependentCallersShareOneRotation(t *testing.T) {
	instanceA := realVisibilityTestRedis(t)
	instanceB := realVisibilityTestRedis(t)
	ctx := context.Background()
	key := fmt.Sprintf("test:cursor:%d", time.Now().UnixNano())

	const groupCount = 4
	const totalTicks = 20

	seen := make([]int64, 0, totalTicks)
	for i := 0; i < totalTicks; i++ {
		// Alternate which "instance" wins this tick — mirrors production,
		// where either replica may win a given tick's dedup claim.
		caller := instanceA
		if i%2 == 1 {
			caller = instanceB
		}
		pos, err := caller.GetAndAdvanceCursor(ctx, key, groupCount)
		if err != nil {
			t.Fatalf("tick %d: GetAndAdvanceCursor: %v", i, err)
		}
		seen = append(seen, pos)
	}

	// Strictly the rotation 0,1,2,3,0,1,2,3,... no matter which instance
	// made each call — proof the position is shared via Redis, not
	// restarted per caller.
	for i, pos := range seen {
		want := int64(i % groupCount)
		if pos != want {
			t.Fatalf("tick %d: got position %d, want %d (full sequence: %v)", i, pos, want, seen)
		}
	}

	// Even distribution: every position appears exactly totalTicks/groupCount
	// times, confirming no position is starved or over-served.
	counts := make(map[int64]int)
	for _, pos := range seen {
		counts[pos]++
	}
	for p := int64(0); p < groupCount; p++ {
		if counts[p] != totalTicks/groupCount {
			t.Errorf("position %d seen %d times, want %d", p, counts[p], totalTicks/groupCount)
		}
	}
}

// TestGetAndAdvanceCursor_ShrinkingGroupCountStillYieldsValidIndex covers the
// documented edge case: the group list can shrink between ticks. The
// returned position must always be a valid index into a list of the CURRENT
// (possibly smaller) length, never a stale absolute index computed against
// an earlier, larger count.
func TestGetAndAdvanceCursor_ShrinkingGroupCountStillYieldsValidIndex(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	key := fmt.Sprintf("test:cursor:%d", time.Now().UnixNano())

	// Advance the underlying counter well past a small count first.
	for i := 0; i < 10; i++ {
		if _, err := s.GetAndAdvanceCursor(ctx, key, 9); err != nil {
			t.Fatalf("warm-up call %d: %v", i, err)
		}
	}

	// The group list now shrinks drastically (e.g. many groups removed).
	const shrunkCount = 2
	for i := 0; i < 5; i++ {
		pos, err := s.GetAndAdvanceCursor(ctx, key, shrunkCount)
		if err != nil {
			t.Fatalf("post-shrink call %d: %v", i, err)
		}
		if pos < 0 || pos >= shrunkCount {
			t.Fatalf("post-shrink call %d: position %d out of range [0,%d)", i, pos, shrunkCount)
		}
	}
}

// TestGetAndAdvanceCursor_RejectsNonPositiveGroupCount documents the
// caller contract: this method must never be called with groupCount <= 0
// (callers check len(groupIDs) == 0 and skip the tick before ever reaching
// here) — verifying it fails loudly instead of silently dividing by zero or
// returning a misleading position.
func TestGetAndAdvanceCursor_RejectsNonPositiveGroupCount(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	key := fmt.Sprintf("test:cursor:%d", time.Now().UnixNano())

	if _, err := s.GetAndAdvanceCursor(ctx, key, 0); err == nil {
		t.Fatal("expected an error for groupCount == 0")
	}
	if _, err := s.GetAndAdvanceCursor(ctx, key, -1); err == nil {
		t.Fatal("expected an error for a negative groupCount")
	}
}

// TestGetAndAdvanceCursor_DifferentKeysDoNotShareState confirms the two
// sweeps (admin-reconcile, chat-status) — each passing a distinct key — get
// fully independent rotations even when called the same number of times
// with different group counts.
func TestGetAndAdvanceCursor_DifferentKeysDoNotShareState(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	keyA := fmt.Sprintf("test:cursor:a:%d", suffix)
	keyB := fmt.Sprintf("test:cursor:b:%d", suffix)

	// Advance key A three times with a count of 5.
	for i := 0; i < 3; i++ {
		if _, err := s.GetAndAdvanceCursor(ctx, keyA, 5); err != nil {
			t.Fatalf("keyA call %d: %v", i, err)
		}
	}

	// key B must still start fresh at position 0, unaffected by key A's
	// three prior calls.
	pos, err := s.GetAndAdvanceCursor(ctx, keyB, 5)
	if err != nil {
		t.Fatalf("keyB first call: %v", err)
	}
	if pos != 0 {
		t.Fatalf("keyB first call: got position %d, want 0 (keys must not share state)", pos)
	}
}

// TestGetAndAdvanceCursor_RedisUnavailableFailsClosed covers the "Redis
// unreachable" behavior callers must handle: a *Store pointed at an address
// with nothing listening must return an error (never fall back to a
// zero/default position), so call sites skip the tick's sweep work entirely
// rather than silently reintroducing an in-process counter.
func TestGetAndAdvanceCursor_RedisUnavailableFailsClosed(t *testing.T) {
	// A local address nothing is listening on. Deliberately does not use
	// realVisibilityTestRedis's skip-if-unreachable helper — this test's
	// whole point is to exercise the unreachable path itself.
	s := New("127.0.0.1:1", "", 0, 0, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if _, err := s.GetAndAdvanceCursor(ctx, "test:cursor:unreachable", 5); err == nil {
		t.Fatal("expected an error when Redis is unreachable, got nil")
	}
}
