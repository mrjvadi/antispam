// mute_test.go exercises moderation.mute end to end, following
// ban_test.go's pattern. An unspecified duration means permanent (0),
// exactly like ban — a live bug report ("سکوت never lasts more than an
// hour") caught an earlier revision defaulting an unspecified mute to
// 3600s (1h); these tests pin the corrected permanent-by-default behavior
// and confirm an explicit duration still works exactly as given.
package commandengine_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestMutePipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "mute")
	action, err := h.Action()
	if err != nil {
		t.Fatalf("h.Action() error = %v", err)
	}
	if action != models.ActionMute {
		t.Fatalf("mute.yaml execution.action must map to models.ActionMute, got %v", action)
	}
}

func muteEvent() models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   "mute",
	}
}

// TestExecute_MuteReplyNoDuration_IsPermanent pins the correct behavior:
// "سکوت" alone, in reply, with no duration argument, means an indefinite
// (permanent) mute — Duration 0, matching ban's own unspecified-duration
// semantics — not a silent 1-hour default (the reported bug).
func TestExecute_MuteReplyNoDuration_IsPermanent(t *testing.T) {
	h := initEngineFor(t, "mute")
	event := muteEvent()
	event.ReplyToID = 999
	event.TargetID = 4242

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return event.TargetID, nil
		},
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	if result.Duration != 0 {
		t.Fatalf("Duration = %d, want 0 (permanent for an unspecified mute)", result.Duration)
	}
	if len(spy.published) != 1 || spy.published[0].Duration != 0 || spy.published[0].Action != models.ActionMute {
		t.Fatalf("unexpected published request: %+v", spy.published)
	}
	if !spy.evidenceRecorded {
		t.Fatal("expected moderation evidence to be recorded for mute")
	}
}

// TestExecute_MuteWithExplicitDuration confirms an explicit duration is
// used as-is, never overridden by the permanent default.
func TestExecute_MuteWithExplicitDuration(t *testing.T) {
	h := initEngineFor(t, "mute")
	event := muteEvent()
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
	if result.Duration != 7200 {
		t.Fatalf("Duration = %d, want 7200 (2h) — an explicit duration must never be overridden by the permanent default", result.Duration)
	}
	if result.ParsedArgs["reason"] != "spamming again" {
		t.Fatalf("ParsedArgs[reason] = %q, want %q", result.ParsedArgs["reason"], "spamming again")
	}
	if spy.auditWritten[0].Metadata["reason"] != "spamming again" {
		t.Fatalf("audit Metadata[reason] = %v, want %q", spy.auditWritten[0].Metadata["reason"], "spamming again")
	}
}

// TestExecute_MuteNoReplyNumericTargetOnly_IsPermanent is the no-reply
// counterpart: a bare numeric id with nothing else must still resolve
// duration 0 (permanent), and must never let SplitArgsRemainder's
// target-stripping interfere with duration parsing (e.g. by leaving the
// stripped target token behind to be misread as a duration).
func TestExecute_MuteNoReplyNumericTargetOnly_IsPermanent(t *testing.T) {
	h := initEngineFor(t, "mute")
	event := muteEvent()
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
	if spy.published[0].UserID != 2426443 {
		t.Fatalf("published UserID = %d, want 2426443", spy.published[0].UserID)
	}
	if result.Duration != 0 {
		t.Fatalf("Duration = %d, want 0 (permanent)", result.Duration)
	}
}

func TestExecute_MuteProtectedTargetDenied(t *testing.T) {
	h := initEngineFor(t, "mute")
	event := muteEvent()
	event.TargetID = 99

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return event.TargetID, nil
		},
		protectedFunc: func(ctx context.Context, groupID, actorID, targetID int64) (bool, bool, error) {
			return true, true, nil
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
		t.Fatal("a protected-target denial must never publish the mute action")
	}
}
