// demote_test.go exercises moderation.demote end to end. Demote has no
// bespoke behavior at all in the old system (mapCommandToAction's Demote
// case always returns (models.ActionDemote, 0)) and is not in
// harmfulModerationActions/manualModerationActions, so these tests confirm
// the plain-ActionType path plus the additive "reason" capability, and
// that no protected-target check or evidence recording ever fires for it
// even when the fake protectedFunc would otherwise deny.
package commandengine_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestDemotePipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "demote")
	action, err := h.Action()
	if err != nil {
		t.Fatalf("h.Action() error = %v", err)
	}
	if action != models.ActionDemote {
		t.Fatalf("demote.yaml execution.action must map to models.ActionDemote, got %v", action)
	}
}

func demoteEvent() models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   "demote",
	}
}

func TestExecute_ReplyDemote(t *testing.T) {
	h := initEngineFor(t, "demote")
	event := demoteEvent()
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
	if len(spy.published) != 1 || spy.published[0].Action != models.ActionDemote || spy.published[0].UserID != 4242 {
		t.Fatalf("unexpected published request: %+v", spy.published)
	}
}

func TestExecute_UsernameOrNumericIDDemote(t *testing.T) {
	h := initEngineFor(t, "demote")
	event := demoteEvent()
	event.Args = "@former_admin"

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
		t.Fatalf("expected user 777 to be demoted, got %+v", spy.published)
	}
}

func TestExecute_DemoteNoReplyNumericTargetWithReason(t *testing.T) {
	h := initEngineFor(t, "demote")
	event := demoteEvent()
	event.Args = "2426443 نقض قوانین ادمینی"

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
	if got := result.ParsedArgs["reason"]; got != "نقض قوانین ادمینی" {
		t.Fatalf("ParsedArgs[reason] = %q, want %q", got, "نقض قوانین ادمینی")
	}
}

// TestExecute_DemoteNeverChecksProtectedTarget confirms demote is
// genuinely NOT gated the way ban/kick/mute are: even a protectedFunc that
// would deny everything must never be consulted at all, because
// demote.yaml declares no policy.protected_targets — matching the old
// generic tail, where demote was never in harmfulModerationActions.
func TestExecute_DemoteNeverChecksProtectedTarget(t *testing.T) {
	h := initEngineFor(t, "demote")
	event := demoteEvent()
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
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	if called {
		t.Fatal("IsProtectedTarget must never be consulted for demote — it has no policy.protected_targets")
	}
	if len(spy.published) != 1 {
		t.Fatal("expected the demote action to publish, unaffected by the (never-called) protectedFunc")
	}
	if spy.evidenceRecorded {
		t.Fatal("demote must never record moderation evidence")
	}
}
