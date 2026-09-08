package redisstore

import (
	"context"
	"testing"
	"time"
)

// TestIncrAntiBetrayal_CountsWithinWindow covers plan 090's sliding-window
// counter: each call reports how many actions have landed for this
// (group, admin) pair in the trailing window, including the call itself.
func TestIncrAntiBetrayal_CountsWithinWindow(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	groupID := time.Now().UnixNano()
	adminID := groupID + 1

	for i := int64(1); i <= 5; i++ {
		n, err := s.IncrAntiBetrayal(ctx, groupID, adminID, time.Minute)
		if err != nil {
			t.Fatalf("IncrAntiBetrayal call %d: %v", i, err)
		}
		if n != i {
			t.Fatalf("IncrAntiBetrayal call %d = %d, want %d", i, n, i)
		}
	}
}

// TestIncrAntiBetrayal_SeparatesAdminsAndGroups proves the counter is
// scoped per (group, admin), not shared — a busy admin in one group must
// never push a different admin (or the same admin in a different group)
// toward the threshold.
func TestIncrAntiBetrayal_SeparatesAdminsAndGroups(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	groupA := time.Now().UnixNano()
	groupB := groupA + 1
	adminX := groupA + 2
	adminY := groupA + 3

	if _, err := s.IncrAntiBetrayal(ctx, groupA, adminX, time.Minute); err != nil {
		t.Fatalf("IncrAntiBetrayal: %v", err)
	}
	if _, err := s.IncrAntiBetrayal(ctx, groupA, adminX, time.Minute); err != nil {
		t.Fatalf("IncrAntiBetrayal: %v", err)
	}

	// Different admin, same group — starts fresh at 1.
	n, err := s.IncrAntiBetrayal(ctx, groupA, adminY, time.Minute)
	if err != nil {
		t.Fatalf("IncrAntiBetrayal: %v", err)
	}
	if n != 1 {
		t.Fatalf("a different admin's counter = %d, want 1 (must not share adminX's count)", n)
	}

	// Same admin, different group — also starts fresh at 1.
	n, err = s.IncrAntiBetrayal(ctx, groupB, adminX, time.Minute)
	if err != nil {
		t.Fatalf("IncrAntiBetrayal: %v", err)
	}
	if n != 1 {
		t.Fatalf("the same admin's counter in a different group = %d, want 1 (must not share group A's count)", n)
	}
}

// TestIncrAntiBetrayal_SlidingWindowEvictsOldActions is the test that a
// FIXED window (INCR+EXPIRE, reset on a wall-clock boundary) would fail:
// an action just outside the window must stop counting, without waiting
// for any wall-clock boundary — see antiBetrayalIncrScript's own doc
// comment for why this project deliberately chose a sliding window.
func TestIncrAntiBetrayal_SlidingWindowEvictsOldActions(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	groupID := time.Now().UnixNano()
	adminID := groupID + 1

	// A 1-second window: two actions now, count = 2.
	if _, err := s.IncrAntiBetrayal(ctx, groupID, adminID, time.Second); err != nil {
		t.Fatalf("IncrAntiBetrayal: %v", err)
	}
	n, err := s.IncrAntiBetrayal(ctx, groupID, adminID, time.Second)
	if err != nil {
		t.Fatalf("IncrAntiBetrayal: %v", err)
	}
	if n != 2 {
		t.Fatalf("count = %d, want 2", n)
	}

	// Wait past the window — both earlier actions must have aged out, so
	// the next call starts counting from 1 again, not 3.
	time.Sleep(1200 * time.Millisecond)
	n, err = s.IncrAntiBetrayal(ctx, groupID, adminID, time.Second)
	if err != nil {
		t.Fatalf("IncrAntiBetrayal: %v", err)
	}
	if n != 1 {
		t.Fatalf("count after the window elapsed = %d, want 1 (old actions must be evicted)", n)
	}
}

// TestResetAntiBetrayal_ClearsTheCounter covers the demotion-time cleanup:
// after a reset, the very next action starts a fresh count at 1, not
// wherever the pre-reset count left off.
func TestResetAntiBetrayal_ClearsTheCounter(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	groupID := time.Now().UnixNano()
	adminID := groupID + 1

	for i := 0; i < 3; i++ {
		if _, err := s.IncrAntiBetrayal(ctx, groupID, adminID, time.Minute); err != nil {
			t.Fatalf("IncrAntiBetrayal: %v", err)
		}
	}

	if err := s.ResetAntiBetrayal(ctx, groupID, adminID); err != nil {
		t.Fatalf("ResetAntiBetrayal: %v", err)
	}

	n, err := s.IncrAntiBetrayal(ctx, groupID, adminID, time.Minute)
	if err != nil {
		t.Fatalf("IncrAntiBetrayal after reset: %v", err)
	}
	if n != 1 {
		t.Fatalf("count after reset = %d, want 1", n)
	}
}
