// unban_test.go exercises moderation.unban end to end. Unban reverses a
// ban and is explicitly excluded from both harmfulModerationActions and
// manualModerationActions (moderationevidence.go: a reversal is the
// false-POSITIVE signal, mined separately by learning-worker — treating it
// as evidence of bad content would invert its meaning), so these tests
// confirm the plain-ActionType path with no protected-target check and no
// evidence recording, plus the additive "reason" capability.
package commandengine_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestUnbanPipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "unban")
	action, err := h.Action()
	if err != nil {
		t.Fatalf("h.Action() error = %v", err)
	}
	if action != models.ActionUnban {
		t.Fatalf("unban.yaml execution.action must map to models.ActionUnban, got %v", action)
	}
}

func unbanEvent() models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   "unban",
	}
}

func TestExecute_ReplyUnban(t *testing.T) {
	h := initEngineFor(t, "unban")
	event := unbanEvent()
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
	if len(spy.published) != 1 || spy.published[0].Action != models.ActionUnban || spy.published[0].UserID != 4242 {
		t.Fatalf("unexpected published request: %+v", spy.published)
	}
	if spy.evidenceRecorded {
		t.Fatal("unban must never record moderation evidence — it's the false-positive signal, mined separately")
	}
}

func TestExecute_NoReplyNumericTargetOnlyUnban(t *testing.T) {
	h := initEngineFor(t, "unban")
	event := unbanEvent()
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
}

func TestExecute_UsernameUnbanWithReason(t *testing.T) {
	h := initEngineFor(t, "unban")
	event := unbanEvent()
	event.Args = "@wronglyBanned appeal accepted"

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return 555, nil
		},
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	if spy.published[0].UserID != 555 {
		t.Fatalf("published UserID = %d, want 555", spy.published[0].UserID)
	}
	if got := result.ParsedArgs["reason"]; got != "appeal accepted" {
		t.Fatalf("ParsedArgs[reason] = %q, want %q", got, "appeal accepted")
	}
}

func TestExecute_UnbanNeverChecksProtectedTarget(t *testing.T) {
	h := initEngineFor(t, "unban")
	event := unbanEvent()
	event.TargetID = 99

	called := false
	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return event.TargetID, nil
		},
		protectedFunc: func(ctx context.Context, groupID, actorID, targetID int64) (bool, bool, error) {
			called = true
			return true, true, nil
		},
	}
	_, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil {
		t.Fatalf("Execute error = %v", err)
	}
	if called {
		t.Fatal("IsProtectedTarget must never be consulted for unban — it has no policy.protected_targets")
	}
}
