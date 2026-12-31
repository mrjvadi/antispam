package dispatcher

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// dryrun_test.go covers the 2026-08-26 fix: every dispatcher structural
// lock (edited-message, reply/external-reply, anonymous-admin, guest-bot,
// join/service-message locks, media-type/spoiler locks, poll/contact/
// location/dice/venue/game/story/giveaway/checklist) used to call
// publishDelete/publishPolicyOrDelete unconditionally, bypassing
// Settings.DryRunEnabled entirely — a live inconsistency with
// message-analyzer's Rule Engine path, which has respected DryRunEnabled
// since plan 042. publishDelete/publishPolicyOrDelete now both route
// through publishOrDryRun, which this file exercises directly.
//
// Neither *publisher.Publisher nor *pgstore.Store can be faked from this
// package (both require live NATS/Postgres connections, matching this
// project's existing testing boundary — see tests/unit/analyzer/
// dry_run_test.go's own comment on why AnalyzeWithSettings only verifies
// flag propagation, not the actual audit write). The regression guarantee
// this file proves instead: a nil *publisher.Publisher panics the instant
// its Publish method is actually called (p.timeout dereferences a nil
// receiver) — exactly the same technique contenttypelocks_test.go and
// digiantilocks_test.go already rely on to prove "this code path was
// reached" without a live NATS connection. So:
//   - DryRunEnabled: true must never panic (the real-publish branch is
//     never taken, and a nil d.pg is a no-op per publishOrDryRun's own
//     nil-guard) — this is the "writes an audit row instead of a real
//     delete" guarantee, restated as "never reaches the real delete."
//   - DryRunEnabled: false must still panic on a nil pub — proving the
//     real-publish branch IS taken, i.e. behavior is byte-identical to
//     before this change for every group that has never touched dry-run.

func noopLogDispatcher() *Dispatcher {
	return &Dispatcher{log: logger.Nop()}
}

func mustPanic(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Errorf("%s: expected a panic (proving the real publish path was reached), got none", name)
		}
	}()
	fn()
}

func mustNotPanic(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s: unexpected panic — dry run must never reach the real publish path: %v", name, r)
		}
	}()
	fn()
}

func TestPublishOrDryRun_DryRunEnabled_NeverReachesRealPublish(t *testing.T) {
	d := noopLogDispatcher() // pub == nil, pg == nil
	settings := groupsettings.Settings{DryRunEnabled: true}
	action := models.ActionRequest{GroupID: -100123, UserID: 555, MessageID: 42, Action: models.ActionDelete, Reason: "blocked by group lock"}

	mustNotPanic(t, "publishOrDryRun/dry-run-on", func() {
		if err := d.publishOrDryRun(context.Background(), settings, action); err != nil {
			t.Errorf("publishOrDryRun returned an error in dry-run mode: %v", err)
		}
	})
}

func TestPublishOrDryRun_DryRunDisabled_StillPublishesForReal(t *testing.T) {
	d := noopLogDispatcher() // pub == nil
	settings := groupsettings.Settings{DryRunEnabled: false}
	action := models.ActionRequest{GroupID: -100123, UserID: 555, MessageID: 42, Action: models.ActionDelete, Reason: "blocked by group lock"}

	mustPanic(t, "publishOrDryRun/dry-run-off", func() {
		_ = d.publishOrDryRun(context.Background(), settings, action)
	})
}

// TestPublishDelete_ThreadsDryRunThrough proves the wiring at the level
// every structural-lock call site in routemessage.go actually calls:
// publishDelete itself, not just its internal helper.
func TestPublishDelete_ThreadsDryRunThrough(t *testing.T) {
	d := noopLogDispatcher()

	mustNotPanic(t, "publishDelete/dry-run-on", func() {
		if err := d.publishDelete(context.Background(), &groupsettings.Snapshot{Settings: groupsettings.Settings{DryRunEnabled: true}}, 555, false, -100123, 42); err != nil {
			t.Errorf("publishDelete returned an error in dry-run mode: %v", err)
		}
	})
	mustPanic(t, "publishDelete/dry-run-off", func() {
		_ = d.publishDelete(context.Background(), &groupsettings.Snapshot{Settings: groupsettings.Settings{DryRunEnabled: false}}, 555, false, -100123, 42)
	})
}

// TestPublishPolicyOrDelete_ThreadsDryRunThrough covers both branches of
// policyOrDeleteActions (policy configured and not) under both DryRun
// states — mode-configured locks (e.g. a group that set "قفل ریپلای
// مسدود") must be just as silent in dry-run as a plain delete-only lock.
func TestPublishPolicyOrDelete_ThreadsDryRunThrough(t *testing.T) {
	d := noopLogDispatcher()

	noPolicy := groupsettings.Settings{DryRunEnabled: true}
	mustNotPanic(t, "publishPolicyOrDelete/no-policy/dry-run-on", func() {
		if err := d.publishPolicyOrDelete(context.Background(), &groupsettings.Snapshot{Settings: noPolicy}, -100123, 555, false, 42, "content.reply"); err != nil {
			t.Errorf("publishPolicyOrDelete returned an error in dry-run mode: %v", err)
		}
	})

	withPolicy := groupsettings.Settings{
		DryRunEnabled: true,
		Policies: map[models.PolicyKey]models.PolicySpec{
			"content.reply": {Enabled: true, Delete: true, Action: models.PolicyActionBan},
		},
	}
	mustNotPanic(t, "publishPolicyOrDelete/ban-policy/dry-run-on", func() {
		if err := d.publishPolicyOrDelete(context.Background(), &groupsettings.Snapshot{Settings: withPolicy}, -100123, 555, false, 42, "content.reply"); err != nil {
			t.Errorf("publishPolicyOrDelete returned an error in dry-run mode: %v", err)
		}
	})

	mustPanic(t, "publishPolicyOrDelete/no-policy/dry-run-off", func() {
		_ = d.publishPolicyOrDelete(context.Background(), &groupsettings.Snapshot{Settings: groupsettings.Settings{DryRunEnabled: false}}, -100123, 555, false, 42, "content.reply")
	})

	live := groupsettings.Settings{
		DryRunEnabled: false,
		Policies: map[models.PolicyKey]models.PolicySpec{
			"content.reply": {Enabled: true, Delete: true, Action: models.PolicyActionBan},
		},
	}
	mustPanic(t, "publishPolicyOrDelete/ban-policy/dry-run-off", func() {
		_ = d.publishPolicyOrDelete(context.Background(), &groupsettings.Snapshot{Settings: live}, -100123, 555, false, 42, "content.reply")
	})
}

// TestDryRunAuditEntry_MatchesAnalyzerShape pins the exact field mapping
// dryRunAuditEntry builds — see analyzer.go's own dry-run branch for the
// shape this must match: TelegramAPIResult "dry_run", MessageID carried in
// Metadata (audit_log has no dedicated message_id column).
func TestDryRunAuditEntry_MatchesAnalyzerShape(t *testing.T) {
	action := models.ActionRequest{
		GroupID: -100123, UserID: 555, MessageID: 42,
		Action: models.ActionBan, Reason: "blocked by group lock",
	}
	entry := dryRunAuditEntry(context.Background(), action)

	if entry.GroupID != action.GroupID {
		t.Errorf("GroupID = %d, want %d", entry.GroupID, action.GroupID)
	}
	if entry.TargetID != action.UserID {
		t.Errorf("TargetID = %d, want %d (action.UserID)", entry.TargetID, action.UserID)
	}
	if entry.Action != string(models.ActionBan) {
		t.Errorf("Action = %q, want %q", entry.Action, models.ActionBan)
	}
	if entry.Reason != action.Reason {
		t.Errorf("Reason = %q, want %q", entry.Reason, action.Reason)
	}
	if entry.TelegramAPIResult != "dry_run" {
		t.Errorf("TelegramAPIResult = %q, want %q", entry.TelegramAPIResult, "dry_run")
	}
	if got, ok := entry.Metadata["message_id"]; !ok || got != action.MessageID {
		t.Errorf("Metadata[message_id] = %v, want %v", got, action.MessageID)
	}
}
