package executor_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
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
		WriteAuditLog:     func(ctx context.Context, entry pgstore.AuditEntry) error { return nil },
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

// TestExecute_FleetCheckFailsClosed is the fix court's rule
// (fix-COURT.md §1.2): unknown standing never publishes a punitive
// action. A failing IsFleetAccount lookup refuses, exactly like an
// unknown immunity lookup.
func TestExecute_FleetCheckFailsClosed(t *testing.T) {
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
	if result.Deny != executor.DenyImmunityUnknown {
		t.Fatalf("expected DenyImmunityUnknown on a failed lookup (fail-closed), got %q", result.Deny)
	}
	if published {
		t.Fatal("a failed fleet-account lookup must fail closed, not publish")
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

// TestExecute_ImmuneTargetRefused covers the court's manual-immunity
// matrix in the declarative engine: VIP/exempt/admin/creator refuse a
// manual mute, unknown immunity refuses, and the refusal is audited.
func TestExecute_ImmuneTargetRefused(t *testing.T) {
	def := loadModerationDef(t, "mute")
	for _, kind := range []string{"vip", "exempt", "admin", "creator"} {
		var published bool
		var audits int
		deps := executor.Deps{
			ResolveTarget: func(ctx context.Context, event models.CommandEvent) (int64, error) { return 555, nil },
			IsImmune: func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
				return true, kind, nil
			},
			Publish: func(ctx context.Context, subject string, req models.ActionRequest) error {
				published = true
				return nil
			},
			PublishBestEffort: func(ctx context.Context, subject string, req models.ActionRequest) {},
			WriteAuditLog: func(ctx context.Context, entry pgstore.AuditEntry) error {
				audits++
				return nil
			},
		}
		event := models.CommandEvent{TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 5}, ReplyToID: 4}
		result, err := executor.Execute(context.Background(), deps, def, event)
		if err != nil {
			t.Fatalf("kind %s: %v", kind, err)
		}
		if result.Deny == executor.DenyNone || published {
			t.Fatalf("kind %s: immune target must refuse, deny=%q published=%v", kind, result.Deny, published)
		}
		if audits != 1 {
			t.Fatalf("kind %s: refusal must be audited once, got %d", kind, audits)
		}
	}
	// Unknown immunity refuses too.
	deps := executor.Deps{
		ResolveTarget: func(ctx context.Context, event models.CommandEvent) (int64, error) { return 555, nil },
		IsImmune: func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
			return false, "", errors.New("down")
		},
		Publish: func(ctx context.Context, subject string, req models.ActionRequest) error {
			t.Fatal("unknown immunity must not publish")
			return nil
		},
		PublishBestEffort: func(ctx context.Context, subject string, req models.ActionRequest) {},
	}
	event := models.CommandEvent{TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 5}, ReplyToID: 4}
	result, err := executor.Execute(context.Background(), deps, def, event)
	if err != nil || result.Deny != executor.DenyImmunityUnknown {
		t.Fatalf("unknown immunity: deny=%q err=%v", result.Deny, err)
	}
}

// TestExecute_AuditFailureDoesNotPublish: a punitive action whose
// audit intent row cannot be written is never published and the
// error surfaces instead of a fake success.
func TestExecute_AuditFailureDoesNotPublish(t *testing.T) {
	def := loadModerationDef(t, "ban")
	var published bool
	deps := executor.Deps{
		ResolveTarget: func(ctx context.Context, event models.CommandEvent) (int64, error) { return 555, nil },
		IsImmune: func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
			return false, "", nil
		},
		Publish: func(ctx context.Context, subject string, req models.ActionRequest) error {
			published = true
			return nil
		},
		PublishBestEffort: func(ctx context.Context, subject string, req models.ActionRequest) {},
		WriteAuditLog: func(ctx context.Context, entry pgstore.AuditEntry) error {
			return errors.New("audit down")
		},
	}
	event := models.CommandEvent{TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 5}, ReplyToID: 4}
	if _, err := executor.Execute(context.Background(), deps, def, event); err == nil {
		t.Fatal("audit failure must surface as an error")
	}
	if published {
		t.Fatal("audit failure must not publish the ban")
	}
}

// TestExecute_NoAuditWriterDoesNotPublish: an unwired audit writer is
// an audit failure, never a silent skip into an unaudited ban.
func TestExecute_NoAuditWriterDoesNotPublish(t *testing.T) {
	def := loadModerationDef(t, "ban")
	var published bool
	deps := executor.Deps{
		ResolveTarget: func(ctx context.Context, event models.CommandEvent) (int64, error) { return 555, nil },
		IsImmune: func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
			return false, "", nil
		},
		Publish: func(ctx context.Context, subject string, req models.ActionRequest) error {
			published = true
			return nil
		},
		PublishBestEffort: func(ctx context.Context, subject string, req models.ActionRequest) {},
	}
	event := models.CommandEvent{TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 5}, ReplyToID: 4}
	if _, err := executor.Execute(context.Background(), deps, def, event); err == nil {
		t.Fatal("missing audit writer must surface as an error")
	}
	if published {
		t.Fatal("missing audit writer must not publish the ban")
	}
}

// TestExecute_PunitiveRequestCarriesOrigin: Producer/AuthorID/
// DecisionID/ActorID ride on the published request.
func TestExecute_PunitiveRequestCarriesOrigin(t *testing.T) {
	def := loadModerationDef(t, "ban")
	var got models.ActionRequest
	deps := executor.Deps{
		ResolveTarget: func(ctx context.Context, event models.CommandEvent) (int64, error) { return 555, nil },
		IsImmune: func(ctx context.Context, groupID, targetID int64) (bool, string, error) {
			return false, "", nil
		},
		Publish: func(ctx context.Context, subject string, req models.ActionRequest) error {
			got = req
			return nil
		},
		PublishBestEffort: func(ctx context.Context, subject string, req models.ActionRequest) {},
		WriteAuditLog:     func(ctx context.Context, entry pgstore.AuditEntry) error { return nil },
	}
	event := models.CommandEvent{TextEvent: models.TextEvent{ChatID: -100, UserID: 9, MessageID: 5}, ReplyToID: 4}
	if _, err := executor.Execute(context.Background(), deps, def, event); err != nil {
		t.Fatal(err)
	}
	if got.Producer == "" || got.AuthorID != 555 || got.ActorID != 9 || got.DecisionID == "" {
		t.Fatalf("origin fields missing: %+v", got)
	}
}

// Dry-run manual command (P0-4): a punitive command in a dry-run group
// is not published; it is denied dry_run, answered clearly and audited
// with outcome=dry_run. An unreadable dry-run setting denies too.
func TestExecute_DryRunRefusesPunitiveCommand(t *testing.T) {
	def := loadModerationDef(t, "ban")
	const targetID = int64(555)

	for name, isDryRun := range map[string]func(ctx context.Context, groupID int64) (bool, error){
		"dry_run":         func(ctx context.Context, groupID int64) (bool, error) { return true, nil },
		"dry_run_unknown": func(ctx context.Context, groupID int64) (bool, error) { return false, errors.New("settings down") },
	} {
		var published []models.ActionRequest
		var audits []pgstore.AuditEntry
		deps := executor.Deps{
			ResolveTarget: func(ctx context.Context, event models.CommandEvent) (int64, error) { return targetID, nil },
			IsImmune: func(ctx context.Context, groupID, tid int64) (bool, string, error) {
				return false, "", nil
			},
			IsDryRun: isDryRun,
			Publish: func(ctx context.Context, subject string, req models.ActionRequest) error {
				published = append(published, req)
				return nil
			},
			PublishBestEffort: func(ctx context.Context, subject string, req models.ActionRequest) {
				published = append(published, req)
			},
			WriteAuditLog: func(ctx context.Context, entry pgstore.AuditEntry) error {
				audits = append(audits, entry)
				return nil
			},
		}
		event := models.CommandEvent{TextEvent: models.TextEvent{ChatID: -100, UserID: 9}, ReplyToID: 3}
		result, err := executor.Execute(context.Background(), deps, def, event)
		if err != nil {
			t.Fatalf("%s: Execute error: %v", name, err)
		}
		wantDeny := executor.DenyDryRun
		if name == "dry_run_unknown" {
			wantDeny = executor.DenyDryRunUnknown
		}
		if result.Deny != wantDeny {
			t.Fatalf("%s: Deny=%q want %q", name, result.Deny, wantDeny)
		}
		for _, r := range published {
			if r.IsPunitive() {
				t.Fatalf("%s: punitive action published in dry-run group: %+v", name, r)
			}
		}
		// Clear reply was sent.
		replied := false
		for _, r := range published {
			if r.Action == models.ActionSendMessage && r.Reason != "" {
				replied = true
			}
		}
		if !replied {
			t.Fatalf("%s: no clear refusal reply, published=%+v", name, published)
		}
		if len(audits) != 1 {
			t.Fatalf("%s: audits=%+v", name, audits)
		}
		wantOutcome := "dry_run"
		if name == "dry_run_unknown" {
			wantOutcome = "refused_dry_run_unknown"
		}
		if audits[0].Metadata["outcome"] != wantOutcome {
			t.Fatalf("%s: audit outcome=%v want %s", name, audits[0].Metadata["outcome"], wantOutcome)
		}
	}
}
