// Package commandengine_test exercises shared/commandengine end to end
// for the Phase 0 pilot command (/ban), at the logic level — no live
// Telegram/NATS/Postgres/Redis, matching this repo's existing
// tests/unit/<package> convention (see tests/unit/cmdhandler,
// tests/unit/rules).
//
// services/command-handler/cmdhandler.Handler's real dependencies (NATS
// JetStream, Redis, Postgres, Mongo) are all unexported fields with no
// test-construction seam, and cmdhandler.resolveTarget/isProtectedTarget
// are themselves unexported methods on it — by design, per the plan's own
// resolver-sharing analysis (see shared/commandengine/resolver's doc
// comment). So this test exercises executor.Execute directly with fake
// Deps standing in for those methods — exactly the same seam
// services/command-handler/cmdhandler/commandengine.go's real
// engineDeps() wires with the real bound methods in production. What
// resolveTarget/isProtectedTarget themselves decide for a reply/
// @username/numeric-id/protected-admin input is unchanged, existing logic
// already covered by services/command-handler/cmdhandler's own test
// suite — not duplicated here.
//
// "ban-with-insufficient-permission is still denied" is covered by
// TestBanPermission_StillGatesUpstreamOfTheEngine below: the executor
// itself never checks permission at all (by design — see handler.go's
// generic tail comment on the ONE integration point, placed AFTER the
// existing, unmodified checkCapability gate) — this test instead pins
// that shared/commands.Get("ban").Perm (what that upstream gate reads)
// is unchanged by the new engine being wired in.
package commandengine_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/services/command-handler/cmdhandler"
	"github.com/mrjvadi/antispamV2/shared/commandengine"
	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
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

func initEngine(t *testing.T) *registry.Definition {
	t.Helper()
	if err := commandengine.Init(filepath.Join(repoRoot(t), "config"), nil); err != nil {
		t.Fatalf("commandengine.Init error = %v", err)
	}
	def, ok := commandengine.LookupDefinition(commands.Ban)
	if !ok {
		t.Fatal("expected ban to resolve through the new engine")
	}
	return def
}

// spyDeps records every call the executor makes, so tests can assert
// exactly what happened without any real infrastructure.
type spyDeps struct {
	published         []models.ActionRequest
	bestEffort        []models.ActionRequest
	auditWritten      []pgstore.AuditEntry
	evidenceRecorded  bool
	resolveTargetFunc func(ctx context.Context, event models.CommandEvent) (int64, error)
	protectedFunc     func(ctx context.Context, groupID, actorID, targetID int64) (bool, bool, error)
	publishErr        error
}

func (s *spyDeps) deps() executor.Deps {
	return executor.Deps{
		ResolveTarget:     s.resolveTargetFunc,
		IsProtectedTarget: s.protectedFunc,
		Publish: func(ctx context.Context, subject string, req models.ActionRequest) error {
			if s.publishErr != nil {
				return s.publishErr
			}
			s.published = append(s.published, req)
			return nil
		},
		PublishBestEffort: func(ctx context.Context, subject string, req models.ActionRequest) {
			s.bestEffort = append(s.bestEffort, req)
		},
		ConfirmText: func(ctx context.Context, event models.CommandEvent, action models.ActionType, targetID int64, duration int) string {
			return "confirmed"
		},
		WriteAuditLog: func(ctx context.Context, entry pgstore.AuditEntry) error {
			s.auditWritten = append(s.auditWritten, entry)
			return nil
		},
		RecordEvidence: func(ctx context.Context, groupID, targetID, adminID int64, action string) {
			s.evidenceRecorded = true
		},
		Lang:               func(ctx context.Context, groupID int64) locale.Lang { return locale.DefaultLang },
		ParseDuration:      cmdhandler.ParseDuration,
		SplitArgsRemainder: cmdhandler.SplitArgsRemainder,
	}
}

func baseEvent() models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   "ban",
	}
}

func TestBanPipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngine(t)
	action, err := h.Action()
	if err != nil {
		t.Fatalf("h.Action() error = %v", err)
	}
	if action != models.ActionBan {
		t.Fatalf("ban.yaml execution.action must map to models.ActionBan, got %v", action)
	}
}

func TestBanPermission_StillGatesUpstreamOfTheEngine(t *testing.T) {
	initEngine(t)
	// This is what handle()'s existing, unmodified generic permission gate
	// (checkCapability, called BEFORE the engine hand-off — see
	// handler.go's own comment on that ordering) reads for "ban". If this
	// ever changed to something other than PermBan, a non-admin would
	// start being able to reach the engine at all — this pins that it
	// hasn't.
	if got := cmdhandler.RequiredPermission("ban"); got != groupsettings.PermBan {
		t.Fatalf("RequiredPermission(\"ban\") = %d, want groupsettings.PermBan (%d)", got, groupsettings.PermBan)
	}
	spec, ok := commands.Get(commands.Ban)
	if !ok || spec.Perm != groupsettings.PermBan {
		t.Fatalf("commands.Get(Ban) = %+v, %v — want Perm == PermBan", spec, ok)
	}
}

func TestExecute_ReplyBan(t *testing.T) {
	h := initEngine(t)
	event := baseEvent()
	event.ReplyToID = 999
	event.TargetID = 4242 // dispatcher populates this from the replied-to message's sender

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return event.TargetID, nil // matches resolveTarget's own reply-shortcut behavior
		},
	}

	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil {
		t.Fatalf("Execute error = %v", err)
	}
	if result.Deny != "" {
		t.Fatalf("unexpected deny: %v", result.Deny)
	}
	if len(spy.published) != 1 {
		t.Fatalf("expected exactly 1 published action, got %d", len(spy.published))
	}
	req := spy.published[0]
	if req.Action != models.ActionBan || req.UserID != 4242 || req.GroupID != -100 {
		t.Fatalf("unexpected published request: %+v", req)
	}
	if len(spy.auditWritten) != 1 || spy.auditWritten[0].Action != string(models.ActionBan) {
		t.Fatalf("expected an audit row with Action=%q, got %+v", models.ActionBan, spy.auditWritten)
	}
	// See command.schema.json's own doc comment: the audit row's Action
	// stays the OLD lowercase string; the standardized name only appears
	// in Metadata, so live SQL consumers filtering `action IN ('ban', ...)`
	// (shared/pgstore/store.go, learning.go) are unaffected.
	if got := spy.auditWritten[0].Metadata["engine_event"]; got != "USER_BANNED" {
		t.Fatalf("expected Metadata[engine_event] = USER_BANNED, got %v", got)
	}
	if !spy.evidenceRecorded {
		t.Fatal("expected moderation evidence to be recorded for a harmful, protected-target-gated action like ban")
	}
	// A reply target's own message must be queued for cleanup too, same as
	// the old generic tail.
	foundReplyCleanup := false
	for _, r := range spy.bestEffort {
		if r.MessageID == 999 && r.Action == models.ActionDelete {
			foundReplyCleanup = true
		}
	}
	if !foundReplyCleanup {
		t.Fatal("expected the replied-to message to be queued for deletion")
	}
}

func TestExecute_UsernameOrNumericIDBan(t *testing.T) {
	// Both @username and a bare numeric id resolve through the same
	// resolveTarget seam — from the executor's point of view they are
	// indistinguishable (resolveTarget already did the work), so one fake
	// standing in for "resolveTarget decided the target is 777" covers
	// both real-world input shapes identically.
	h := initEngine(t)
	event := baseEvent()
	event.Args = "@spammer"

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return 777, nil
		},
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	if len(spy.published) != 1 || spy.published[0].UserID != 777 {
		t.Fatalf("expected user 777 to be banned, got %+v", spy.published)
	}
}

// TestExecute_NoReplyNumericTargetWithReason pins a real admin example
// ("بن 2426443 بخاطر تبلیغات" — no reply, bare numeric id, then a reason,
// no duration) that a code-review pass caught as broken before this test
// existed: SplitArgsRemainder wasn't wired into Execute's parsing yet, so
// the leading "2426443" — already correctly claimed as the target by
// resolveTarget's own splitCommandArgs-backed logic — was ALSO handed to
// parser.Parse untouched, which (per parser's own documented "bare number
// is a duration in minutes" rule) misread it as a ~4.6-year ban duration
// instead of leaving duration at 0 and reason as "بخاطر تبلیغات". Uses the
// REAL cmdhandler.SplitArgsRemainder (not a stub) specifically so this
// test would have caught that regression.
func TestExecute_NoReplyNumericTargetWithReason(t *testing.T) {
	h := initEngine(t)
	event := baseEvent()
	event.Args = "2426443 بخاطر تبلیغات"

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			// Matches what the real resolveTarget/splitCommandArgs would
			// decide for this exact args string: a bare leading number
			// with no reply and no duration-unit word adjacent to it is
			// the target, not a duration.
			return 2426443, nil
		},
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	if len(spy.published) != 1 || spy.published[0].UserID != 2426443 {
		t.Fatalf("expected user 2426443 to be banned, got %+v", spy.published)
	}
	if result.Duration != 0 {
		t.Fatalf("Duration = %d, want 0 — the target id must never be misread as a duration", result.Duration)
	}
	if spy.published[0].Duration != 0 {
		t.Fatalf("published Duration = %d, want 0", spy.published[0].Duration)
	}
	if got := result.ParsedArgs["reason"]; got != "بخاطر تبلیغات" {
		t.Fatalf("ParsedArgs[reason] = %q, want %q", got, "بخاطر تبلیغات")
	}
	if got := spy.auditWritten[0].Metadata["reason"]; got != "بخاطر تبلیغات" {
		t.Fatalf("audit Metadata[reason] = %v, want %q", got, "بخاطر تبلیغات")
	}
}

// TestExecute_NoReplyNumericTargetOnly pins the simplest real example
// ("بن 2426443" — bare id, no reason, no duration): target resolves
// correctly and nothing is left over to misparse.
func TestExecute_NoReplyNumericTargetOnly(t *testing.T) {
	h := initEngine(t)
	event := baseEvent()
	event.Args = "2426443"

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return 2426443, nil
		},
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	if spy.published[0].UserID != 2426443 || spy.published[0].Duration != 0 {
		t.Fatalf("published = %+v, want UserID=2426443 Duration=0", spy.published[0])
	}
	if got, ok := result.ParsedArgs["reason"]; ok && got != "" {
		t.Fatalf("ParsedArgs[reason] = %q, want empty", got)
	}
}

// Court category 7: a known admin whose command is refused gets a
// short reason, not silence. The punitive action itself must still
// never publish, and no audit row is written for an action that was
// never even targeted.
func TestExecute_TargetNotFoundRepliesWithReason(t *testing.T) {
	h := initEngine(t)
	event := baseEvent()

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return 0, errors.New("no target: use reply or provide @username/user_id")
		},
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil {
		t.Fatalf("Execute error = %v", err)
	}
	if result.Deny != executor.DenyTargetNotFound {
		t.Fatalf("Deny = %v, want DenyTargetNotFound", result.Deny)
	}
	if len(spy.published) != 0 {
		t.Fatal("a target-resolution failure must not publish the moderation action")
	}
	if len(spy.auditWritten) != 0 {
		t.Fatalf("no audit row for an untargeted refusal, got %+v", spy.auditWritten)
	}
	// Exactly the refusal reason plus command cleanup, nothing else.
	if len(spy.bestEffort) != 2 {
		t.Fatalf("expected refusal reply + command cleanup, got %+v", spy.bestEffort)
	}
	reply := spy.bestEffort[0]
	if reply.Action != models.ActionSendMessage || !strings.Contains(reply.Reason, "هدف پیدا نشد") {
		t.Fatalf("refusal reply = %+v, want a send-message naming the missing target", reply)
	}
	if spy.bestEffort[1].Action != models.ActionDelete || spy.bestEffort[1].MessageID != event.MessageID {
		t.Fatalf("second best-effort = %+v, want command-message cleanup", spy.bestEffort[1])
	}
}

func TestExecute_WithDurationAndReason(t *testing.T) {
	h := initEngine(t)
	event := baseEvent()
	event.TargetID = 55
	event.Args = "2h spamming again"

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return event.TargetID, nil
		},
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	// The live moderation action's duration comes from the existing,
	// unmodified cmdhandler.ParseDuration — byte-identical to today.
	if result.Duration != 7200 {
		t.Fatalf("Duration = %d, want 7200 (2h)", result.Duration)
	}
	if spy.published[0].Duration != 7200 {
		t.Fatalf("published Duration = %d, want 7200", spy.published[0].Duration)
	}
	// The new, additive capability: a free-text reason, captured by the
	// generic parser and recorded in audit metadata — the old system
	// discarded this text entirely.
	if result.ParsedArgs["reason"] != "spamming again" {
		t.Fatalf("ParsedArgs[reason] = %q, want %q", result.ParsedArgs["reason"], "spamming again")
	}
	if spy.auditWritten[0].Metadata["reason"] != "spamming again" {
		t.Fatalf("audit Metadata[reason] = %v, want %q", spy.auditWritten[0].Metadata["reason"], "spamming again")
	}
}

func TestExecute_ProtectedTargetOwnerDenied(t *testing.T) {
	h := initEngine(t)
	event := baseEvent()
	event.TargetID = 99

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return event.TargetID, nil
		},
		protectedFunc: func(ctx context.Context, groupID, actorID, targetID int64) (bool, bool, error) {
			return true, true, nil // blocked, is-creator
		},
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil {
		t.Fatalf("Execute error = %v", err)
	}
	if result.Deny != executor.DenyProtectedOwner {
		t.Fatalf("Deny = %v, want DenyProtectedOwner", result.Deny)
	}
	if len(spy.published) != 0 {
		t.Fatal("a protected-target denial must never publish the moderation action")
	}
	// Court categories 2+3: the refusal itself is audited with actor,
	// target and outcome — a denied attempt must leave a trace.
	if len(spy.auditWritten) != 1 {
		t.Fatalf("expected exactly 1 refusal audit row, got %+v", spy.auditWritten)
	}
	row := spy.auditWritten[0]
	if row.ActorID != event.UserID || row.TargetID != 99 || row.GroupID != event.ChatID {
		t.Fatalf("refusal audit row = %+v, want actor/target/group of the attempt", row)
	}
	if row.Metadata["outcome"] != "refused_immune" || row.Metadata["immunity_kind"] != "creator" {
		t.Fatalf("refusal audit metadata = %+v, want outcome=refused_immune kind=creator", row.Metadata)
	}
	// And the admin is told why, in the group.
	foundReply := false
	for _, r := range spy.bestEffort {
		if r.Action == models.ActionSendMessage && strings.Contains(r.Reason, "سازنده") {
			foundReply = true
		}
	}
	if !foundReply {
		t.Fatalf("expected a refusal reply naming the creator immunity, got %+v", spy.bestEffort)
	}
}

func TestExecute_ProtectedTargetAdminDenied(t *testing.T) {
	h := initEngine(t)
	event := baseEvent()
	event.TargetID = 98

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return event.TargetID, nil
		},
		protectedFunc: func(ctx context.Context, groupID, actorID, targetID int64) (bool, bool, error) {
			return true, false, nil // blocked, NOT creator (a fellow admin)
		},
	}
	result, _ := executor.Execute(context.Background(), spy.deps(), h, event)
	if result.Deny != executor.DenyProtectedAdmin {
		t.Fatalf("Deny = %v, want DenyProtectedAdmin", result.Deny)
	}
	if len(spy.published) != 0 {
		t.Fatal("a protected-target denial must never publish the moderation action")
	}
}

func TestExecute_PublishFailurePropagatesAsError(t *testing.T) {
	h := initEngine(t)
	event := baseEvent()
	event.TargetID = 1

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return event.TargetID, nil
		},
		publishErr: errors.New("nats: publish timeout"),
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err == nil {
		t.Fatal("expected Execute to surface a publish error so the caller can Nak/retry")
	}
	if result.Deny != executor.DenyPublishFailed {
		t.Fatalf("Deny = %v, want DenyPublishFailed", result.Deny)
	}
	if spy.evidenceRecorded {
		t.Fatal("a failed publish must not record moderation evidence for an action that never went out")
	}
	if len(spy.published) != 0 {
		t.Fatalf("failed publish must not count as published, got %+v", spy.published)
	}
	// Court category 3: the audit INTENT row is written before
	// publishing, so a publish failure leaves exactly that one row —
	// outcome "queued", never a success claim — and the error above
	// still propagates for Nak/retry.
	if len(spy.auditWritten) != 1 {
		t.Fatalf("expected exactly 1 pre-publish intent audit row, got %+v", spy.auditWritten)
	}
	row := spy.auditWritten[0]
	if row.ActorID != event.UserID || row.TargetID != 1 {
		t.Fatalf("intent audit row = %+v, want actor/target of the attempt", row)
	}
	if row.Metadata["outcome"] != "queued" || row.Metadata["producer"] != "commandengine/manual" {
		t.Fatalf("intent audit metadata = %+v, want outcome=queued producer=commandengine/manual", row.Metadata)
	}
}
