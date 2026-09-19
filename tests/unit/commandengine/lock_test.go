// lock_test.go exercises moderation.lock/moderation.unlock end to end —
// the "settings_toggle" shape this task adds alongside Phase 0/1's plain
// ActionType shape (see ban_test.go's own package doc comment for the
// general fake-Deps testing philosophy this file follows identically).
//
// Every real input shape the old dispatch (services/command-handler/
// cmdhandler/handler.go's models.ActionLockGroup/ActionReopenGroup block,
// plus locktext.go/lockmode.go) supported is covered here: bare toggle
// ("قفل لینک"), toggle with mode ("قفل لینک اخطار"), topic-qualified
// ("قفل لینک این تاپیک", both inside and outside a topic), the
// whole-group qualifier ("قفل گروه"), and the "bare/unrecognized word
// does nothing" safety rule. Most tests use fake
// SplitTopicQualifier/SplitLockMode/ResolveLockCommand (proving
// executor.ExecuteLock's OWN sequencing/branching logic in isolation,
// exactly like ban_test.go's resolveTargetFunc fakes prove Execute's own
// logic); TestExecuteLock_RealParsing_LockLinkWithMode additionally wires
// in the REAL cmdhandler functions (SplitTopicQualifier/SplitLockMode/
// ResolveLockCommand), following TestExecute_NoReplyNumericTargetWithReason
// (ban_test.go)'s own precedent for pinning a real parsing regression.
package commandengine_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/services/command-handler/cmdhandler"
	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/models"
)

type lockNameCall struct {
	key    string
	locked bool
}

type lockModeCall struct {
	key, mode    string
	durationSecs int
}

type lockTopicCall struct {
	key      string
	locked   bool
	topicID  int64
	callSeen bool
}

// spyLockDeps embeds spyDeps (ban_test.go/helpers_test.go's own spy) so
// the "whole group" branch's delegation to the plain executor.Execute
// path can be observed with the exact same published/bestEffort/
// auditWritten fields every other test in this package already uses.
type spyLockDeps struct {
	spyDeps

	topicQualifierFunc func(args string) (string, bool)
	lockModeFunc       func(args string) (string, string, int)
	resolveFunc        func(args string) (string, bool, bool)

	nameCalls  []lockNameCall
	modeCalls  []lockModeCall
	topicCalls []lockTopicCall
}

func (s *spyLockDeps) deps() executor.LockDeps {
	return executor.LockDeps{
		Deps:                s.spyDeps.deps(),
		SplitTopicQualifier: s.topicQualifierFunc,
		SplitLockMode:       s.lockModeFunc,
		ResolveLockCommand:  s.resolveFunc,
		HandleLockNameCommand: func(ctx context.Context, event models.CommandEvent, toggleKey string, locked bool) {
			s.nameCalls = append(s.nameCalls, lockNameCall{toggleKey, locked})
		},
		HandleLockModeCommand: func(ctx context.Context, event models.CommandEvent, toggleKey string, mode string, durationSecs int) {
			s.modeCalls = append(s.modeCalls, lockModeCall{toggleKey, mode, durationSecs})
		},
		HandleLockNameCommandForTopic: func(ctx context.Context, event models.CommandEvent, toggleKey string, locked bool, topicID int64) {
			s.topicCalls = append(s.topicCalls, lockTopicCall{toggleKey, locked, topicID, true})
		},
	}
}

func lockEvent(args string) models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   "lock",
		Args:      args,
	}
}

func unlockEvent(args string) models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   "unlock",
		Args:      args,
	}
}

func TestLockPipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "lock")
	if !h.IsSettingsToggle() {
		t.Fatal("lock.yaml must be Kind == settings_toggle")
	}
	if !h.LockDirectionLocked() {
		t.Fatal("lock.yaml direction must be \"lock\"")
	}
	if !h.SupportsLockMode() {
		t.Fatal("lock.yaml must support a trailing mode word")
	}
	action, err := h.Action()
	if err != nil || action != models.ActionLockGroup {
		t.Fatalf("h.Action() = %v, %v; want models.ActionLockGroup, nil", action, err)
	}
}

func TestUnlockPipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "unlock")
	if !h.IsSettingsToggle() {
		t.Fatal("unlock.yaml must be Kind == settings_toggle")
	}
	if h.LockDirectionLocked() {
		t.Fatal("unlock.yaml direction must be \"unlock\"")
	}
	if h.SupportsLockMode() {
		t.Fatal("unlock.yaml must NOT support a trailing mode word")
	}
	action, err := h.Action()
	if err != nil || action != models.ActionReopenGroup {
		t.Fatalf("h.Action() = %v, %v; want models.ActionReopenGroup, nil", action, err)
	}
}

// TestExecuteLock_BareToggle covers "قفل لینک" — a plain named-lock
// toggle, no mode, no topic qualifier.
func TestExecuteLock_BareToggle(t *testing.T) {
	h := initEngineFor(t, "lock")
	event := lockEvent("لینک")

	spy := &spyLockDeps{
		topicQualifierFunc: func(args string) (string, bool) { return args, false },
		resolveFunc:        func(args string) (string, bool, bool) { return "link", false, true },
	}
	result, err := executor.ExecuteLock(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteLock() = %+v, %v", result, err)
	}
	if len(spy.nameCalls) != 1 || spy.nameCalls[0] != (lockNameCall{"link", true}) {
		t.Fatalf("expected HandleLockNameCommand(\"link\", true), got %+v", spy.nameCalls)
	}
	if len(spy.modeCalls) != 0 || len(spy.topicCalls) != 0 {
		t.Fatalf("mode/topic handlers must not fire for a bare toggle, got mode=%+v topic=%+v", spy.modeCalls, spy.topicCalls)
	}
	if len(spy.published) != 0 {
		t.Fatal("a named-lock toggle must never publish a models.ActionRequest — it mutates settings directly")
	}
}

// TestExecuteLock_BareToggleUnlock covers "باز لینک" — the unlock
// direction's own plain toggle, locked must be false.
func TestExecuteLock_BareToggleUnlock(t *testing.T) {
	h := initEngineFor(t, "unlock")
	event := unlockEvent("لینک")

	spy := &spyLockDeps{
		topicQualifierFunc: func(args string) (string, bool) { return args, false },
		resolveFunc:        func(args string) (string, bool, bool) { return "link", false, true },
		lockModeFunc: func(args string) (string, string, int) {
			t.Fatal("SplitLockMode must never be called for unlock — supports_mode is false")
			return args, "", 0
		},
	}
	result, err := executor.ExecuteLock(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteLock() = %+v, %v", result, err)
	}
	if len(spy.nameCalls) != 1 || spy.nameCalls[0] != (lockNameCall{"link", false}) {
		t.Fatalf("expected HandleLockNameCommand(\"link\", false), got %+v", spy.nameCalls)
	}
}

// TestExecuteLock_WithMode covers "قفل لینک اخطار" — the trailing mode
// word routes to HandleLockModeCommand instead of HandleLockNameCommand.
func TestExecuteLock_WithMode(t *testing.T) {
	h := initEngineFor(t, "lock")
	event := lockEvent("لینک اخطار")

	spy := &spyLockDeps{
		topicQualifierFunc: func(args string) (string, bool) { return args, false },
		lockModeFunc: func(args string) (string, string, int) {
			if args != "لینک اخطار" {
				t.Fatalf("SplitLockMode got %q, want the untouched args (topic qualifier never matched)", args)
			}
			return "لینک", "warn", 0
		},
		resolveFunc: func(args string) (string, bool, bool) {
			if args != "لینک" {
				t.Fatalf("ResolveLockCommand got %q, want the mode-stripped remainder", args)
			}
			return "link", false, true
		},
	}
	result, err := executor.ExecuteLock(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteLock() = %+v, %v", result, err)
	}
	if len(spy.modeCalls) != 1 || spy.modeCalls[0] != (lockModeCall{"link", "warn", 0}) {
		t.Fatalf("expected HandleLockModeCommand(\"link\", \"warn\"), got %+v", spy.modeCalls)
	}
	if len(spy.nameCalls) != 0 {
		t.Fatalf("HandleLockNameCommand must not fire when a mode was recognized, got %+v", spy.nameCalls)
	}
}

// TestExecuteLock_TopicQualified_InsideTopic covers "قفل لینک این تاپیک"
// sent from inside a forum topic — writes a topic override, not the
// group-wide field.
func TestExecuteLock_TopicQualified_InsideTopic(t *testing.T) {
	h := initEngineFor(t, "lock")
	event := lockEvent("لینک این تاپیک")
	event.MessageThreadID = 777

	spy := &spyLockDeps{
		topicQualifierFunc: func(args string) (string, bool) { return "لینک", true },
		resolveFunc: func(args string) (string, bool, bool) {
			if args != "لینک" {
				t.Fatalf("ResolveLockCommand got %q, want the topic-qualifier-stripped remainder", args)
			}
			return "link", false, true
		},
	}
	result, err := executor.ExecuteLock(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteLock() = %+v, %v", result, err)
	}
	if len(spy.topicCalls) != 1 || spy.topicCalls[0].key != "link" || !spy.topicCalls[0].locked || spy.topicCalls[0].topicID != 777 {
		t.Fatalf("expected HandleLockNameCommandForTopic(\"link\", true, 777), got %+v", spy.topicCalls)
	}
	if len(spy.nameCalls) != 0 || len(spy.modeCalls) != 0 {
		t.Fatalf("plain/mode handlers must not fire for a topic-scoped command, got name=%+v mode=%+v", spy.nameCalls, spy.modeCalls)
	}
}

// TestExecuteLock_TopicQualified_OutsideTopic covers "قفل لینک این تاپیک"
// sent OUTSIDE any forum topic — must be rejected with a reply, never
// silently applied group-wide.
func TestExecuteLock_TopicQualified_OutsideTopic(t *testing.T) {
	h := initEngineFor(t, "lock")
	event := lockEvent("لینک این تاپیک")
	event.MessageThreadID = 0

	spy := &spyLockDeps{
		topicQualifierFunc: func(args string) (string, bool) { return "لینک", true },
		resolveFunc:        func(args string) (string, bool, bool) { return "link", false, true },
	}
	result, err := executor.ExecuteLock(context.Background(), spy.deps(), h, event)
	if err != nil {
		t.Fatalf("ExecuteLock error = %v", err)
	}
	if result.Deny != executor.DenyLockNotInTopic {
		t.Fatalf("Deny = %v, want DenyLockNotInTopic", result.Deny)
	}
	if len(spy.topicCalls) != 0 || len(spy.nameCalls) != 0 {
		t.Fatal("no settings write may happen when the topic qualifier is used outside a topic")
	}
	foundReply := false
	for _, r := range spy.bestEffort {
		if r.Action == models.ActionSendMessage {
			foundReply = true
		}
	}
	if !foundReply {
		t.Fatal("expected the \"not in topic\" reply to be sent")
	}
}

// TestExecuteLock_Unrecognized covers a bare/unknown word after قفل —
// "بره قفل هیچ‌کاری نمی‌کنه": no reply, no settings write.
func TestExecuteLock_Unrecognized(t *testing.T) {
	h := initEngineFor(t, "lock")
	event := lockEvent("")

	spy := &spyLockDeps{
		topicQualifierFunc: func(args string) (string, bool) { return args, false },
		resolveFunc:        func(args string) (string, bool, bool) { return "", false, false },
	}
	result, err := executor.ExecuteLock(context.Background(), spy.deps(), h, event)
	if err != nil {
		t.Fatalf("ExecuteLock error = %v", err)
	}
	if result.Deny != executor.DenyLockNotRecognized {
		t.Fatalf("Deny = %v, want DenyLockNotRecognized", result.Deny)
	}
	if len(spy.nameCalls) != 0 || len(spy.modeCalls) != 0 || len(spy.topicCalls) != 0 || len(spy.bestEffort) != 0 || len(spy.published) != 0 {
		t.Fatal("an unrecognized lock word must have zero side effects")
	}
}

// TestExecuteLock_WholeGroup covers "قفل گروه" — the ONE input shape
// that genuinely is a plain ActionType command: it must fall through to
// the exact same executor.Execute path ban/mute/etc. use, publishing
// models.ActionLockGroup with no target.
func TestExecuteLock_WholeGroup(t *testing.T) {
	h := initEngineFor(t, "lock")
	event := lockEvent("گروه")

	spy := &spyLockDeps{
		topicQualifierFunc: func(args string) (string, bool) { return args, false },
		resolveFunc:        func(args string) (string, bool, bool) { return "", true, true },
	}
	result, err := executor.ExecuteLock(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteLock() = %+v, %v", result, err)
	}
	if len(spy.published) != 1 || spy.published[0].Action != models.ActionLockGroup || spy.published[0].UserID != 0 {
		t.Fatalf("expected exactly one published ActionLockGroup request with no target, got %+v", spy.published)
	}
	if len(spy.nameCalls) != 0 || len(spy.modeCalls) != 0 || len(spy.topicCalls) != 0 {
		t.Fatal("the whole-group branch must never call a named-lock handler")
	}
	if len(spy.auditWritten) != 1 || spy.auditWritten[0].Metadata["engine_event"] != "GROUP_LOCKED" {
		t.Fatalf("expected an audit row with Metadata[engine_event] = GROUP_LOCKED, got %+v", spy.auditWritten)
	}
}

// TestExecuteLock_WholeGroupUnlock is TestExecuteLock_WholeGroup's unlock
// mirror.
func TestExecuteLock_WholeGroupUnlock(t *testing.T) {
	h := initEngineFor(t, "unlock")
	event := unlockEvent("گروه")

	spy := &spyLockDeps{
		topicQualifierFunc: func(args string) (string, bool) { return args, false },
		resolveFunc:        func(args string) (string, bool, bool) { return "", true, true },
	}
	result, err := executor.ExecuteLock(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteLock() = %+v, %v", result, err)
	}
	if len(spy.published) != 1 || spy.published[0].Action != models.ActionReopenGroup {
		t.Fatalf("expected exactly one published ActionReopenGroup request, got %+v", spy.published)
	}
}

// TestExecuteLock_RealParsing_LockLinkWithMode wires in the REAL
// cmdhandler.SplitTopicQualifier/SplitLockMode/ResolveLockCommand
// (rather than fakes) to prove executor.ExecuteLock's own sequencing
// matches production for a genuine admin example: "لینک اخطار" (the
// dispatcher has already stripped the "قفل"/"lock" trigger word itself,
// same as event.Args' own contract everywhere else in this package) must
// resolve to toggleKey "link", mode "warn", not group-wide.
func TestExecuteLock_RealParsing_LockLinkWithMode(t *testing.T) {
	h := initEngineFor(t, "lock")
	event := lockEvent("لینک اخطار")

	spy := &spyLockDeps{
		topicQualifierFunc: cmdhandler.SplitTopicQualifier,
		lockModeFunc:       cmdhandler.SplitLockMode,
		resolveFunc:        cmdhandler.ResolveLockCommand,
	}
	result, err := executor.ExecuteLock(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteLock() = %+v, %v", result, err)
	}
	if len(spy.modeCalls) != 1 || spy.modeCalls[0] != (lockModeCall{"link", "warn", 0}) {
		t.Fatalf("expected the REAL cmdhandler parsing to resolve HandleLockModeCommand(\"link\", \"warn\"), got %+v", spy.modeCalls)
	}
}

// TestExecuteLock_RealParsing_WholeGroupWord proves the real
// cmdhandler.ResolveLockCommand genuinely classifies "گروه"/"group" as
// the whole-group qualifier (not a named lock), and that the resulting
// ParseDuration call on that bare word — reused from Execute's own plain
// path — still comes out to 0, matching mapCommandToAction's own
// hardcoded "لock/unlock is never temporary" behavior.
func TestExecuteLock_RealParsing_WholeGroupWord(t *testing.T) {
	h := initEngineFor(t, "lock")
	event := lockEvent("گروه")

	spy := &spyLockDeps{
		topicQualifierFunc: cmdhandler.SplitTopicQualifier,
		resolveFunc:        cmdhandler.ResolveLockCommand,
	}
	result, err := executor.ExecuteLock(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteLock() = %+v, %v", result, err)
	}
	if len(spy.published) != 1 || spy.published[0].Action != models.ActionLockGroup {
		t.Fatalf("expected the real resolver to classify \"گروه\" as whole-group, got %+v", spy.published)
	}
	if result.Duration != 0 || spy.published[0].Duration != 0 {
		t.Fatalf("Duration = %d / published Duration = %d, want 0 — lock/unlock are never temporary", result.Duration, spy.published[0].Duration)
	}
}
