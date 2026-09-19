// warn_test.go exercises moderation.warn end to end — the
// "warn_escalation" shape this task (Phase 3) adds alongside ban_test.go's
// plain ActionType shape and lock_test.go's settings_toggle shape (see
// ban_test.go's own package doc comment for the general fake-Deps testing
// philosophy this file follows identically).
//
// warn's own real business logic (AddWarn's DB counter, escalation
// threshold, confirmation text) lives entirely inside the real, unmodified
// cmdhandler.handleWarn — not reimplemented or re-tested here (that logic
// already has its own coverage in services/command-handler/cmdhandler's
// test suite). This file proves executor.ExecuteWarn's OWN sequencing:
// target resolution, the protected-target gate, and the decision to call
// (or not call) HandleWarn — exactly like lock_test.go proves
// executor.ExecuteLock's own sequencing without re-testing
// handleLockNameCommand itself.
package commandengine_test

import (
	"context"
	"errors"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/models"
)

type warnCall struct {
	event    models.CommandEvent
	targetID int64
}

// spyWarnDeps embeds spyDeps (ban_test.go/helpers_test.go's own spy) so the
// protected-target denial path's reply/cleanup publish can be observed
// with the exact same bestEffort field every other test in this package
// already uses.
type spyWarnDeps struct {
	spyDeps

	handleWarnErr error
	calls         []warnCall
}

func (s *spyWarnDeps) deps() executor.WarnDeps {
	return executor.WarnDeps{
		Deps: s.spyDeps.deps(),
		HandleWarn: func(ctx context.Context, event models.CommandEvent, targetID int64) error {
			s.calls = append(s.calls, warnCall{event, targetID})
			return s.handleWarnErr
		},
	}
}

func warnEvent(args string) models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   "warn",
		Args:      args,
	}
}

func TestWarnPipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "warn")
	if !h.IsWarnEscalation() {
		t.Fatal("warn.yaml must be Kind == warn_escalation")
	}
	action, err := h.Action()
	if err != nil || action != models.ActionWarn {
		t.Fatalf("h.Action() = %v, %v; want models.ActionWarn, nil", action, err)
	}
}

// TestExecuteWarn_ReplyTarget covers the common case: a reply-based
// target resolves, and HandleWarn is called with it — event.Args must
// reach HandleWarn completely untouched (no SplitArgsRemainder stripping,
// unlike Execute's own ban/mute/kick path — see warn.go's own doc comment
// for why).
func TestExecuteWarn_ReplyTarget(t *testing.T) {
	h := initEngineFor(t, "warn")
	event := warnEvent("spamming again")
	event.ReplyToID = 999
	event.TargetID = 4242

	spy := &spyWarnDeps{
		spyDeps: spyDeps{
			resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
				return event.TargetID, nil
			},
		},
	}
	result, err := executor.ExecuteWarn(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteWarn() = %+v, %v", result, err)
	}
	if len(spy.calls) != 1 || spy.calls[0].targetID != 4242 {
		t.Fatalf("expected HandleWarn(targetID=4242), got %+v", spy.calls)
	}
	if spy.calls[0].event.Args != "spamming again" {
		t.Fatalf("HandleWarn's event.Args = %q, want untouched %q", spy.calls[0].event.Args, "spamming again")
	}
	if result.TargetID != 4242 || result.Action != models.ActionWarn {
		t.Fatalf("unexpected result: %+v", result)
	}
	// ExecuteWarn itself must never publish a models.ActionRequest — every
	// warn side effect (the notice or the escalation) is HandleWarn's own
	// job.
	if len(spy.published) != 0 {
		t.Fatal("ExecuteWarn must never publish a models.ActionRequest directly")
	}
}

// TestExecuteWarn_NoReplyNumericTargetWithReason pins the same real admin
// shape ban_test.go's TestExecute_NoReplyNumericTargetWithReason covers,
// but for warn's OWN (different, unfixed-here) behavior: unlike Execute,
// ExecuteWarn does NOT strip the leading target token out of event.Args
// before handing it to HandleWarn — the real handleWarn computes its own
// reason from the raw string. This test exists specifically so a future
// change that "helpfully" adds SplitArgsRemainder here would fail loudly,
// since that would silently change handleWarn's own reason text.
func TestExecuteWarn_NoReplyNumericTargetWithReason(t *testing.T) {
	h := initEngineFor(t, "warn")
	event := warnEvent("2426443 بخاطر تبلیغات")

	spy := &spyWarnDeps{
		spyDeps: spyDeps{
			resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
				return 2426443, nil
			},
		},
	}
	result, err := executor.ExecuteWarn(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteWarn() = %+v, %v", result, err)
	}
	if len(spy.calls) != 1 || spy.calls[0].targetID != 2426443 {
		t.Fatalf("expected HandleWarn(targetID=2426443), got %+v", spy.calls)
	}
	if spy.calls[0].event.Args != "2426443 بخاطر تبلیغات" {
		t.Fatalf("HandleWarn's event.Args = %q, want the untouched raw string", spy.calls[0].event.Args)
	}
}

func TestExecuteWarn_TargetNotFoundFailsSilentlyLikeToday(t *testing.T) {
	h := initEngineFor(t, "warn")
	event := warnEvent("")

	spy := &spyWarnDeps{
		spyDeps: spyDeps{
			resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
				return 0, errors.New("no target: use reply or provide @username/user_id")
			},
		},
	}
	result, err := executor.ExecuteWarn(context.Background(), spy.deps(), h, event)
	if err != nil {
		t.Fatalf("ExecuteWarn error = %v", err)
	}
	if result.Deny != executor.DenyTargetNotFound {
		t.Fatalf("Deny = %v, want DenyTargetNotFound", result.Deny)
	}
	if len(spy.calls) != 0 {
		t.Fatal("a target-resolution failure must never call HandleWarn")
	}
}

func TestExecuteWarn_ProtectedTargetOwnerDenied(t *testing.T) {
	h := initEngineFor(t, "warn")
	event := warnEvent("")
	event.TargetID = 99

	spy := &spyWarnDeps{
		spyDeps: spyDeps{
			resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
				return event.TargetID, nil
			},
			protectedFunc: func(ctx context.Context, groupID, actorID, targetID int64) (bool, bool, error) {
				return true, true, nil // blocked, is-creator
			},
		},
	}
	result, err := executor.ExecuteWarn(context.Background(), spy.deps(), h, event)
	if err != nil {
		t.Fatalf("ExecuteWarn error = %v", err)
	}
	if result.Deny != executor.DenyProtectedOwner {
		t.Fatalf("Deny = %v, want DenyProtectedOwner", result.Deny)
	}
	if len(spy.calls) != 0 {
		t.Fatal("a protected-target denial must never call HandleWarn")
	}
	foundReply := false
	for _, r := range spy.bestEffort {
		if r.Action == models.ActionSendMessage {
			foundReply = true
		}
	}
	if !foundReply {
		t.Fatal("expected the protected-target denial reply to be sent")
	}
}

func TestExecuteWarn_ProtectedTargetAdminDenied(t *testing.T) {
	h := initEngineFor(t, "warn")
	event := warnEvent("")
	event.TargetID = 98

	spy := &spyWarnDeps{
		spyDeps: spyDeps{
			resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
				return event.TargetID, nil
			},
			protectedFunc: func(ctx context.Context, groupID, actorID, targetID int64) (bool, bool, error) {
				return true, false, nil // blocked, NOT creator (a fellow admin)
			},
		},
	}
	result, _ := executor.ExecuteWarn(context.Background(), spy.deps(), h, event)
	if result.Deny != executor.DenyProtectedAdmin {
		t.Fatalf("Deny = %v, want DenyProtectedAdmin", result.Deny)
	}
	if len(spy.calls) != 0 {
		t.Fatal("a protected-target denial must never call HandleWarn")
	}
}

func TestExecuteWarn_HandleWarnErrorPropagates(t *testing.T) {
	h := initEngineFor(t, "warn")
	event := warnEvent("")
	event.TargetID = 1

	spy := &spyWarnDeps{
		spyDeps: spyDeps{
			resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
				return event.TargetID, nil
			},
		},
		handleWarnErr: errors.New("AddWarn: db timeout"),
	}
	result, err := executor.ExecuteWarn(context.Background(), spy.deps(), h, event)
	if err == nil {
		t.Fatal("expected ExecuteWarn to surface HandleWarn's error so the caller can Nak/retry")
	}
	if result.Deny != executor.DenyPublishFailed {
		t.Fatalf("Deny = %v, want DenyPublishFailed", result.Deny)
	}
}
