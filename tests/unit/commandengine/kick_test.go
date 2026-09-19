// kick_test.go exercises moderation.kick end to end at the logic level,
// following ban_test.go's exact pattern (see that file's own doc comment
// for why executor.Execute is exercised directly with fake Deps rather
// than a live Handler). Kick is one of the "already generic" family —
// same protected-target policy and moderation-evidence membership as ban
// (harmfulModerationActions/manualModerationActions both include Kick) —
// so these tests mirror ban's own protected-target cases directly.
package commandengine_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestKickPipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "kick")
	action, err := h.Action()
	if err != nil {
		t.Fatalf("h.Action() error = %v", err)
	}
	if action != models.ActionKick {
		t.Fatalf("kick.yaml execution.action must map to models.ActionKick, got %v", action)
	}
}

func kickEvent() models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   "kick",
	}
}

func TestExecute_ReplyKick(t *testing.T) {
	h := initEngineFor(t, "kick")
	event := kickEvent()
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
	if len(spy.published) != 1 || spy.published[0].Action != models.ActionKick || spy.published[0].UserID != 4242 {
		t.Fatalf("unexpected published request: %+v", spy.published)
	}
	if !spy.evidenceRecorded {
		t.Fatal("expected moderation evidence to be recorded for kick, matching the old manualModerationActions membership")
	}
	foundReplyCleanup := false
	for _, r := range spy.bestEffort {
		if r.MessageID == 999 && r.Action == models.ActionDelete {
			foundReplyCleanup = true
		}
	}
	if !foundReplyCleanup {
		t.Fatal("expected the replied-to message to be queued for deletion, matching the old harmfulModerationActions behavior")
	}
}

func TestExecute_UsernameOrNumericIDKick(t *testing.T) {
	h := initEngineFor(t, "kick")
	event := kickEvent()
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
		t.Fatalf("expected user 777 to be kicked, got %+v", spy.published)
	}
}

// TestExecute_Kick_NoReplyNumericTargetWithReason repeats ban_test.go's
// TestExecute_NoReplyNumericTargetWithReason shape for kick (no duration
// argument at all — see kick.yaml's own doc comment on why it never
// declares one), confirming SplitArgsRemainder's fix generalizes to a
// command whose Definition has no "duration" argument: a bare leading
// numeric target with no reply must never be misread by the generic text
// parser as part of the trailing reason, and vice versa.
func TestExecute_Kick_NoReplyNumericTargetWithReason(t *testing.T) {
	h := initEngineFor(t, "kick")
	event := kickEvent()
	event.Args = "2426443 بخاطر تبلیغات"

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return 2426443, nil
		},
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	if len(spy.published) != 1 || spy.published[0].UserID != 2426443 {
		t.Fatalf("expected user 2426443 to be kicked, got %+v", spy.published)
	}
	if got := result.ParsedArgs["reason"]; got != "بخاطر تبلیغات" {
		t.Fatalf("ParsedArgs[reason] = %q, want %q", got, "بخاطر تبلیغات")
	}
	if got := spy.auditWritten[0].Metadata["reason"]; got != "بخاطر تبلیغات" {
		t.Fatalf("audit Metadata[reason] = %v, want %q", got, "بخاطر تبلیغات")
	}
}

func TestExecute_KickProtectedTargetOwnerDenied(t *testing.T) {
	h := initEngineFor(t, "kick")
	event := kickEvent()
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
		t.Fatal("a protected-target denial must never publish the kick action")
	}
}

func TestExecute_KickProtectedTargetAdminDenied(t *testing.T) {
	h := initEngineFor(t, "kick")
	event := kickEvent()
	event.TargetID = 98

	spy := &spyDeps{
		resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
			return event.TargetID, nil
		},
		protectedFunc: func(ctx context.Context, groupID, actorID, targetID int64) (bool, bool, error) {
			return true, false, nil
		},
	}
	result, _ := executor.Execute(context.Background(), spy.deps(), h, event)
	if result.Deny != executor.DenyProtectedAdmin {
		t.Fatalf("Deny = %v, want DenyProtectedAdmin", result.Deny)
	}
	if len(spy.published) != 0 {
		t.Fatal("a protected-target denial must never publish the kick action")
	}
}
