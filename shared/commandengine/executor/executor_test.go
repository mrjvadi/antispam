package executor_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.work")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find repo root (go.work) from " + dir)
		}
		dir = parent
	}
}

func loadModerationDef(t *testing.T, legacyID string) *registry.Definition {
	t.Helper()
	reg, err := registry.Load(filepath.Join(repoRoot(t), "config"), nil, nil)
	if err != nil {
		t.Fatalf("registry.Load: %v", err)
	}
	def, ok := reg.ByLegacyID(legacyID)
	if !ok {
		t.Fatalf("definition for legacy id %q not found in registry", legacyID)
	}
	return def
}

// TestExecute_RefusesFleetAccountTarget is the regression test for a real,
// live-reported gap (2026-09-01: "وقتی ادمین نباشه یکی از userbot ها botapi
// میتونه سکوت و همه چیز روش انجام بده و همچنین میتونه پیامش رو پاک کنه") —
// every ban/kick/mute/warn command already migrated to this declarative
// engine (config/commands/moderation/*.yaml) ran with zero fleet-account
// protection: handler.go's own generic-tail guard (added for plan 090) was
// never reachable for these, since a matched Definition runs through
// Execute instead. A userbot account only ever looked safe because
// Telegram itself refuses to let a non-admin bot punish a fellow admin —
// the moment a userbot isn't (yet, or no longer) an admin in a given group,
// that natural protection disappears and this check is what's left.
func TestExecute_RefusesFleetAccountTarget(t *testing.T) {
	def := loadModerationDef(t, "mute")
	const targetID = int64(555)

	var published bool
	deps := executor.Deps{
		ResolveTarget: func(ctx context.Context, event models.CommandEvent) (int64, error) { return targetID, nil },
		IsProtectedTarget: func(ctx context.Context, groupID, actorID, tid int64) (bool, bool, error) {
			return false, false, nil // not a real admin/creator — isolates the fleet check
		},
		IsFleetAccount: func(ctx context.Context, tid int64) (bool, error) {
			if tid != targetID {
				t.Fatalf("IsFleetAccount called with unexpected target %d", tid)
			}
			return true, nil
		},
		Publish: func(ctx context.Context, subject string, req models.ActionRequest) error {
			published = true
			return nil
		},
		PublishBestEffort: func(ctx context.Context, subject string, req models.ActionRequest) {},
	}

	event := models.CommandEvent{TextEvent: models.TextEvent{ChatID: 1, UserID: 2}, ReplyToID: 3}
	result, err := executor.Execute(context.Background(), deps, def, event)
	if err != nil {
		t.Fatalf("Execute returned an error: %v", err)
	}
	if result.Deny != executor.DenyProtectedFleet {
		t.Fatalf("expected Deny=%q, got %q", executor.DenyProtectedFleet, result.Deny)
	}
	if published {
		t.Fatal("Execute published the mute action against a fleet account — it must have been refused instead")
	}
}

// TestExecute_AllowsOrdinaryTargetWhenNotFleet confirms the new check is
// scoped correctly — an ordinary (non-fleet) target must still be muted
// exactly as before this fix.
func TestExecute_AllowsOrdinaryTargetWhenNotFleet(t *testing.T) {
	def := loadModerationDef(t, "mute")
	const targetID = int64(555)

	var published bool
	deps := executor.Deps{
		ResolveTarget: func(ctx context.Context, event models.CommandEvent) (int64, error) { return targetID, nil },
		IsProtectedTarget: func(ctx context.Context, groupID, actorID, tid int64) (bool, bool, error) {
			return false, false, nil
		},
		IsFleetAccount: func(ctx context.Context, tid int64) (bool, error) {
			return false, nil
		},
		Publish: func(ctx context.Context, subject string, req models.ActionRequest) error {
			published = true
			return nil
		},
		PublishBestEffort: func(ctx context.Context, subject string, req models.ActionRequest) {},
	}

	event := models.CommandEvent{TextEvent: models.TextEvent{ChatID: 1, UserID: 2}, ReplyToID: 3}
	result, err := executor.Execute(context.Background(), deps, def, event)
	if err != nil {
		t.Fatalf("Execute returned an error: %v", err)
	}
	if result.Deny != executor.DenyNone {
		t.Fatalf("expected no denial, got %q", result.Deny)
	}
	if !published {
		t.Fatal("Execute did not publish the mute action against an ordinary target")
	}
}

// TestExecute_FleetCheckFailsOpen matches every other live-Telegram/DB
// lookup in this function: a lookup error must never silently block
// moderation, so a failing IsFleetAccount call is treated the same as
// "not a fleet account" — logged by the caller, not by Execute itself.
func TestExecute_FleetCheckFailsOpen(t *testing.T) {
	def := loadModerationDef(t, "mute")
	const targetID = int64(555)

	var published bool
	deps := executor.Deps{
		ResolveTarget: func(ctx context.Context, event models.CommandEvent) (int64, error) { return targetID, nil },
		IsProtectedTarget: func(ctx context.Context, groupID, actorID, tid int64) (bool, bool, error) {
			return false, false, nil
		},
		IsFleetAccount: func(ctx context.Context, tid int64) (bool, error) {
			return false, context.DeadlineExceeded
		},
		Publish: func(ctx context.Context, subject string, req models.ActionRequest) error {
			published = true
			return nil
		},
		PublishBestEffort: func(ctx context.Context, subject string, req models.ActionRequest) {},
	}

	event := models.CommandEvent{TextEvent: models.TextEvent{ChatID: 1, UserID: 2}, ReplyToID: 3}
	result, err := executor.Execute(context.Background(), deps, def, event)
	if err != nil {
		t.Fatalf("Execute returned an error: %v", err)
	}
	if result.Deny != executor.DenyNone {
		t.Fatalf("expected no denial on a failed lookup (fail-open), got %q", result.Deny)
	}
	if !published {
		t.Fatal("a failed fleet-account lookup must fail open, not silently block moderation")
	}
}

// TestExecuteWarn_RefusesFleetAccountTarget is the regression guard for a
// real hole found by driving the live bot (2026-09-03): /ban, /kick and
// /mute aimed at one of this fleet's own userbot accounts were all
// correctly refused, but three warns still escalated into a real mute
// executed against that same account — ExecuteWarn checked
// IsProtectedTarget but never IsFleetAccount, unlike Execute().
func TestExecuteWarn_RefusesFleetAccountTarget(t *testing.T) {
	def := loadModerationDef(t, "warn")
	const targetID = int64(555)

	var warned bool
	deps := executor.WarnDeps{
		Deps: executor.Deps{
			ResolveTarget: func(ctx context.Context, event models.CommandEvent) (int64, error) { return targetID, nil },
			IsProtectedTarget: func(ctx context.Context, groupID, actorID, tid int64) (bool, bool, error) {
				return false, false, nil // not an admin/creator — isolates the fleet check
			},
			IsFleetAccount:    func(ctx context.Context, tid int64) (bool, error) { return true, nil },
			PublishBestEffort: func(ctx context.Context, subject string, req models.ActionRequest) {},
		},
		HandleWarn: func(ctx context.Context, event models.CommandEvent, tid int64) error {
			warned = true
			return nil
		},
	}

	event := models.CommandEvent{TextEvent: models.TextEvent{ChatID: 1, UserID: 2}, ReplyToID: 3}
	result, err := executor.ExecuteWarn(context.Background(), deps, def, event)
	if err != nil {
		t.Fatalf("ExecuteWarn returned an error: %v", err)
	}
	if result.Deny != executor.DenyProtectedFleet {
		t.Fatalf("expected Deny=%q, got %q", executor.DenyProtectedFleet, result.Deny)
	}
	if warned {
		t.Fatal("ExecuteWarn recorded a warn against a fleet account — the counter must never start climbing on an account that can never be punished")
	}
}

// TestExecuteWarn_AllowsOrdinaryTarget confirms the new check is scoped
// correctly and an ordinary member still gets warned exactly as before.
func TestExecuteWarn_AllowsOrdinaryTarget(t *testing.T) {
	def := loadModerationDef(t, "warn")
	const targetID = int64(555)

	var warned bool
	deps := executor.WarnDeps{
		Deps: executor.Deps{
			ResolveTarget: func(ctx context.Context, event models.CommandEvent) (int64, error) { return targetID, nil },
			IsProtectedTarget: func(ctx context.Context, groupID, actorID, tid int64) (bool, bool, error) {
				return false, false, nil
			},
			IsFleetAccount:    func(ctx context.Context, tid int64) (bool, error) { return false, nil },
			PublishBestEffort: func(ctx context.Context, subject string, req models.ActionRequest) {},
		},
		HandleWarn: func(ctx context.Context, event models.CommandEvent, tid int64) error {
			warned = true
			return nil
		},
	}

	event := models.CommandEvent{TextEvent: models.TextEvent{ChatID: 1, UserID: 2}, ReplyToID: 3}
	result, err := executor.ExecuteWarn(context.Background(), deps, def, event)
	if err != nil {
		t.Fatalf("ExecuteWarn returned an error: %v", err)
	}
	if result.Deny != executor.DenyNone {
		t.Fatalf("expected no denial, got %q", result.Deny)
	}
	if !warned {
		t.Fatal("ExecuteWarn did not warn an ordinary target")
	}
}
