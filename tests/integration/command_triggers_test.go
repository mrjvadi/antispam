package integration_test

import (
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/commands"
)

// TestGroupCommandTriggerRoundTrip exercises the per-group custom trigger
// word layer end to end: shared/redisstore's write path, then
// commands.ResolveForGroup reading it back — the real path dispatcher
// takes when a group has renamed a command. Needs real Redis, same
// skip-if-unavailable convention as this package's other integration
// tests (see redisstoreForIntegration in aggregation_test.go).
func TestGroupCommandTriggerRoundTrip(t *testing.T) {
	store := redisstoreForIntegration(t)
	ctx := t.Context()
	groupID := time.Now().UnixNano() // unique per run, no cross-test collisions

	// A word not in the global catalog at all must not resolve for any
	// group before an override is set.
	if _, ok := commands.ResolveForGroup(ctx, store, groupID, "بزن"); ok {
		t.Fatal("unrelated custom word resolved before any override was set")
	}

	t.Cleanup(func() { _ = store.DeleteGroupCommandTrigger(ctx, groupID, string(commands.Ban)) })

	if _, err := store.SetGroupCommandTrigger(ctx, groupID, string(commands.Ban), "بزن"); err != nil {
		t.Fatalf("SetGroupCommandTrigger: %v", err)
	}

	if id, ok := commands.ResolveForGroup(ctx, store, groupID, "بزن"); !ok || id != commands.Ban {
		t.Fatalf("ResolveForGroup(%q) = (%q, %v), want (%q, true)", "بزن", id, ok, commands.Ban)
	}

	// A different, unrelated group must never see this group's override.
	otherGroup := groupID + 1
	if _, ok := commands.ResolveForGroup(ctx, store, otherGroup, "بزن"); ok {
		t.Fatal("custom word leaked across groups")
	}

	// The global catalog must still resolve unaffected for this group too.
	if id, ok := commands.ResolveForGroup(ctx, store, groupID, "ban"); !ok || id != commands.Ban {
		t.Fatalf("global trigger \"ban\" broke after a group override was set: (%q, %v)", id, ok)
	}

	// Replacing the word must retire the old one.
	previous, err := store.SetGroupCommandTrigger(ctx, groupID, string(commands.Ban), "بزنش")
	if err != nil {
		t.Fatalf("SetGroupCommandTrigger (replace): %v", err)
	}
	if previous != "بزن" {
		t.Fatalf("previousWord = %q, want %q", previous, "بزن")
	}
	if _, ok := commands.ResolveForGroup(ctx, store, groupID, "بزن"); ok {
		t.Fatal("old custom word should stop resolving once replaced")
	}
	if id, ok := commands.ResolveForGroup(ctx, store, groupID, "بزنش"); !ok || id != commands.Ban {
		t.Fatalf("new custom word didn't resolve: (%q, %v)", id, ok)
	}

	// Deleting must revert to global-only resolution.
	if err := store.DeleteGroupCommandTrigger(ctx, groupID, string(commands.Ban)); err != nil {
		t.Fatalf("DeleteGroupCommandTrigger: %v", err)
	}
	if _, ok := commands.ResolveForGroup(ctx, store, groupID, "بزنش"); ok {
		t.Fatal("custom word should stop resolving after delete")
	}
	if id, ok := commands.ResolveForGroup(ctx, store, groupID, "ban"); !ok || id != commands.Ban {
		t.Fatalf("global trigger should still resolve after delete: (%q, %v)", id, ok)
	}
}
