package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestPendingGateCoordination covers plan 002's highest-risk uncovered
// primitive: the combined-gate coordination that AddPendingGate/
// RemovePendingGate implement (shared/redisstore/store.go). This exists
// specifically so a user gated by more than one mechanism at once (e.g.
// captcha + forced-join both on) isn't prematurely unmuted by satisfying
// just one — a regression here silently lets an unverified user talk, the
// exact thing the feature prevents.
func TestPendingGateCoordination(t *testing.T) {
	store := redisstoreForIntegration(t)
	ctx := context.Background()

	base := time.Now().UnixNano()

	t.Run("single gate: remove leaves nothing pending", func(t *testing.T) {
		groupID, userID := -(base%1_000_000_000)-1, base%1_000_000_000+1

		if err := store.AddPendingGate(ctx, groupID, userID, models.JoinGateCaptcha); err != nil {
			t.Fatalf("AddPendingGate: %v", err)
		}
		anyRemaining, err := store.RemovePendingGate(ctx, groupID, userID, models.JoinGateCaptcha)
		if err != nil {
			t.Fatalf("RemovePendingGate: %v", err)
		}
		if anyRemaining {
			t.Error("anyRemaining = true, want false — the only gate was just removed, safe to unmute")
		}
	})

	t.Run("two gates: satisfying one must not report safe to unmute", func(t *testing.T) {
		groupID, userID := -(base%1_000_000_000)-2, base%1_000_000_000+2

		if err := store.AddPendingGate(ctx, groupID, userID, models.JoinGateCaptcha); err != nil {
			t.Fatalf("AddPendingGate captcha: %v", err)
		}
		if err := store.AddPendingGate(ctx, groupID, userID, models.JoinGateForcedJoin); err != nil {
			t.Fatalf("AddPendingGate forced_join: %v", err)
		}

		anyRemaining, err := store.RemovePendingGate(ctx, groupID, userID, models.JoinGateCaptcha)
		if err != nil {
			t.Fatalf("RemovePendingGate captcha: %v", err)
		}
		if !anyRemaining {
			t.Fatal("anyRemaining = false after removing only one of two gates — this is the exact regression plan 002 exists to catch: the user would be unmuted while still owing forced-join")
		}

		anyRemaining, err = store.RemovePendingGate(ctx, groupID, userID, models.JoinGateForcedJoin)
		if err != nil {
			t.Fatalf("RemovePendingGate forced_join: %v", err)
		}
		if anyRemaining {
			t.Error("anyRemaining = true after removing the last gate, want false — now safe to unmute")
		}
	})

	t.Run("idempotent add: adding the same gate twice is still one gate", func(t *testing.T) {
		groupID, userID := -(base%1_000_000_000)-3, base%1_000_000_000+3

		if err := store.AddPendingGate(ctx, groupID, userID, models.JoinGateCaptcha); err != nil {
			t.Fatalf("AddPendingGate (1st): %v", err)
		}
		if err := store.AddPendingGate(ctx, groupID, userID, models.JoinGateCaptcha); err != nil {
			t.Fatalf("AddPendingGate (2nd): %v", err)
		}
		anyRemaining, err := store.RemovePendingGate(ctx, groupID, userID, models.JoinGateCaptcha)
		if err != nil {
			t.Fatalf("RemovePendingGate: %v", err)
		}
		if anyRemaining {
			t.Error("anyRemaining = true, want false — it's a set, not a counter, so one remove clears it regardless of how many times it was added")
		}
	})

	t.Run("remove a gate that was never added", func(t *testing.T) {
		groupID, userID := -(base%1_000_000_000)-4, base%1_000_000_000+4

		anyRemaining, err := store.RemovePendingGate(ctx, groupID, userID, models.JoinGateCaptcha)
		if err != nil {
			t.Fatalf("RemovePendingGate on an empty set returned an error: %v", err)
		}
		if anyRemaining {
			t.Error("anyRemaining = true for a set that was never populated — no phantom remaining gates")
		}
	})
}
