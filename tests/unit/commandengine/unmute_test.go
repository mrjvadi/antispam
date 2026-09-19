// unmute_test.go exercises moderation.unmute end to end. Unmute maps onto
// models.ActionUnlock, not a separate ActionUnmute (which doesn't exist)
// — see registry/symbols.go's actionSymbols doc comment — so the first
// test here pins that mapping explicitly, since a typo there would be the
// single easiest way this migration could silently break a live command.
// Like unban, unmute is excluded from both harmfulModerationActions and
// manualModerationActions (the false-positive-signal reasoning applies
// identically), so no protected-target check or evidence recording
// applies here either.
package commandengine_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestUnmutePipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "unmute")
	action, err := h.Action()
	if err != nil {
		t.Fatalf("h.Action() error = %v", err)
	}
	if action != models.ActionUnlock {
		t.Fatalf("unmute.yaml execution.action must map to models.ActionUnlock (not a separate ActionUnmute), got %v", action)
	}
}

func unmuteEvent() models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   "unmute",
	}
}

func TestExecute_ReplyUnmute(t *testing.T) {
	h := initEngineFor(t, "unmute")
	event := unmuteEvent()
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
	if len(spy.published) != 1 || spy.published[0].Action != models.ActionUnlock || spy.published[0].UserID != 4242 {
		t.Fatalf("unexpected published request: %+v", spy.published)
	}
	if spy.evidenceRecorded {
		t.Fatal("unmute must never record moderation evidence — it's the false-positive signal, mined separately")
	}
}

func TestExecute_UsernameOrNumericIDUnmute(t *testing.T) {
	h := initEngineFor(t, "unmute")
	event := unmuteEvent()
	event.Args = "@formerlyMuted"

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return 321, nil
		},
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	if spy.published[0].UserID != 321 || spy.published[0].Action != models.ActionUnlock {
		t.Fatalf("unexpected published request: %+v", spy.published)
	}
}

func TestExecute_NoReplyNumericTargetWithReasonUnmute(t *testing.T) {
	h := initEngineFor(t, "unmute")
	event := unmuteEvent()
	event.Args = "2426443 رفتار خوب داشته"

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
	if got := result.ParsedArgs["reason"]; got != "رفتار خوب داشته" {
		t.Fatalf("ParsedArgs[reason] = %q, want %q", got, "رفتار خوب داشته")
	}
}
