package redisstore

import (
	"context"
	"testing"
	"time"
)

// TestSelfInflictedRestrictMarker covers the Redis half of the 2026-08-28
// mute/join disambiguation fix (see MarkSelfInflictedRestrict's doc comment
// in store.go): dispatcher must be able to consume a marker exactly once,
// and an unmarked (group, user) pair must report "not found" rather than
// erroring.
func TestSelfInflictedRestrictMarker(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	// Unique IDs per run so repeated test executions never collide on a
	// leftover key from a previous run.
	groupID := time.Now().UnixNano()
	userID := groupID + 1

	t.Run("no marker set: consume reports not found, no error", func(t *testing.T) {
		found, err := s.ConsumeSelfInflictedRestrictMarker(ctx, groupID, userID)
		if err != nil {
			t.Fatalf("ConsumeSelfInflictedRestrictMarker: %v", err)
		}
		if found {
			t.Fatal("expected found=false for a (group, user) pair with no marker ever set")
		}
	})

	t.Run("marker set then consumed: found once, gone after", func(t *testing.T) {
		if err := s.MarkSelfInflictedRestrict(ctx, groupID, userID, 5*time.Second); err != nil {
			t.Fatalf("MarkSelfInflictedRestrict: %v", err)
		}

		found, err := s.ConsumeSelfInflictedRestrictMarker(ctx, groupID, userID)
		if err != nil {
			t.Fatalf("ConsumeSelfInflictedRestrictMarker (first): %v", err)
		}
		if !found {
			t.Fatal("expected found=true immediately after MarkSelfInflictedRestrict")
		}

		// A second, unrelated left/kicked->restricted transition for the
		// same user must NOT also be suppressed — the marker only covers
		// the one expected event.
		found, err = s.ConsumeSelfInflictedRestrictMarker(ctx, groupID, userID)
		if err != nil {
			t.Fatalf("ConsumeSelfInflictedRestrictMarker (second): %v", err)
		}
		if found {
			t.Fatal("marker must be consumed (deleted) on first read, not still present on second")
		}
	})

	t.Run("marker expires on its own after ttl", func(t *testing.T) {
		shortLivedUser := userID + 1
		if err := s.MarkSelfInflictedRestrict(ctx, groupID, shortLivedUser, 1*time.Second); err != nil {
			t.Fatalf("MarkSelfInflictedRestrict: %v", err)
		}
		time.Sleep(1500 * time.Millisecond)
		found, err := s.ConsumeSelfInflictedRestrictMarker(ctx, groupID, shortLivedUser)
		if err != nil {
			t.Fatalf("ConsumeSelfInflictedRestrictMarker: %v", err)
		}
		if found {
			t.Fatal("expected marker to have expired after its TTL")
		}
	})
}
