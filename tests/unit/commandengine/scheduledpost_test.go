// scheduledpost_test.go exercises scheduling.schedulepost end to end —
// the "scheduled_post_action" shape this task (Phase 4) adds (see
// ban_test.go's own package doc comment for the general fake-Deps testing
// philosophy this file follows identically).
//
// The real scheduling logic (delay/interval + text/button parsing, the
// pgstore.CreateScheduledPost write, the scheduler.Schedule call,
// confirmation text) lives entirely inside the real, unmodified
// cmdhandler.handleSchedulePostCommand — not reimplemented or re-tested
// here. This file proves executor.ExecuteScheduledPost's OWN dispatch:
// which real function it calls, exactly like federation_test.go proves
// executor.ExecuteFederation's own sequencing.
package commandengine_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/models"
)

type spyScheduledPostDeps struct {
	spyDeps

	schedulePostCalls []models.CommandEvent
}

func (s *spyScheduledPostDeps) deps() executor.ScheduledPostDeps {
	return executor.ScheduledPostDeps{
		Deps: s.spyDeps.deps(),
		HandleSchedulePost: func(ctx context.Context, event models.CommandEvent) {
			s.schedulePostCalls = append(s.schedulePostCalls, event)
		},
	}
}

func scheduledPostEvent(cmd, args string) models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   cmd,
		Args:      args,
	}
}

func TestSchedulePostPipeline_ResolvesThroughEngine(t *testing.T) {
	def := initEngineFor(t, "schedulepost")
	if !def.IsScheduledPostAction() {
		t.Fatal("schedulepost.yaml must be Kind == scheduled_post_action")
	}
	if got := def.ScheduledPostOperation(); got != "create" {
		t.Fatalf("schedulepost.yaml: ScheduledPostOperation() = %q, want %q", got, "create")
	}
}

// TestExecuteScheduledPost_DispatchesToHandleSchedulePost covers
// schedulepost.yaml end to end through ExecuteScheduledPost:
// HandleSchedulePost must be called with the event untouched, and no
// models.ActionRequest is ever published directly by the executor itself
// (the real handleSchedulePostCommand does its own confirm/cleanup
// internally — invisible to this spy, matching production).
func TestExecuteScheduledPost_DispatchesToHandleSchedulePost(t *testing.T) {
	def := initEngineFor(t, "schedulepost")
	event := scheduledPostEvent("schedulepost", "1h Hello world")

	spy := &spyScheduledPostDeps{}
	result, err := executor.ExecuteScheduledPost(context.Background(), spy.deps(), def, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteScheduledPost() = %+v, %v", result, err)
	}
	if len(spy.schedulePostCalls) != 1 {
		t.Fatalf("expected exactly 1 HandleSchedulePost call, got %d", len(spy.schedulePostCalls))
	}
	if spy.schedulePostCalls[0].Args != "1h Hello world" {
		t.Fatalf("HandleSchedulePost's event.Args = %q, want untouched %q", spy.schedulePostCalls[0].Args, "1h Hello world")
	}
	if len(spy.published) != 0 || len(spy.bestEffort) != 0 {
		t.Fatal("ExecuteScheduledPost must never publish a models.ActionRequest directly")
	}
}

// TestExecuteScheduledPost_UnknownOperationIsDenied proves the
// fail-closed contract for a Definition wired to an operation this
// executor doesn't recognize — cannot happen through the real schema
// (enum-constrained to "create" today) but exercised directly here for
// defense in depth, matching listmembership_test.go's own "unknown list"
// coverage.
func TestExecuteScheduledPost_UnknownOperationIsDenied(t *testing.T) {
	def := initEngineFor(t, "schedulepost")
	badDef := *def
	badDef.Execution.ScheduledPostAction.Operation = "cancel"

	spy := &spyScheduledPostDeps{}
	result, err := executor.ExecuteScheduledPost(context.Background(), spy.deps(), &badDef, scheduledPostEvent("schedulepost", ""))
	if err == nil {
		t.Fatal("expected an error for an unrecognized scheduled_post_action operation")
	}
	if result.Deny != executor.DenyUnknownAction {
		t.Fatalf("result.Deny = %q, want %q", result.Deny, executor.DenyUnknownAction)
	}
	if len(spy.schedulePostCalls) != 0 {
		t.Fatal("HandleSchedulePost must never fire for an unrecognized operation")
	}
}
