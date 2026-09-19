// customtitle_test.go exercises users.settitle/users.cleartitle end to
// end — the "custom_title" shape this task (Phase 4) adds (see
// ban_test.go's own package doc comment for the general fake-Deps testing
// philosophy this file follows identically).
//
// The real title-mutation logic (target resolution, title-text
// extraction, mayTitleTarget's authority check, the groupsettings.Store
// call, confirmation text, audit write) lives entirely inside the real,
// unmodified cmdhandler.handleSetTitleCommand/handleClearTitleCommand —
// not reimplemented or re-tested here. This file proves
// executor.ExecuteCustomTitle's OWN dispatch: which real function it
// calls, for each of the two migrated commands — exactly like
// listmembership_test.go proves executor.ExecuteListMembership's own
// sequencing without re-testing handleExemptCommand/handleVIPCommand
// itself.
package commandengine_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/models"
)

type spyTitleDeps struct {
	spyDeps

	setTitleCalls   []models.CommandEvent
	clearTitleCalls []models.CommandEvent
}

func (s *spyTitleDeps) deps() executor.TitleDeps {
	return executor.TitleDeps{
		Deps: s.spyDeps.deps(),
		HandleSetTitle: func(ctx context.Context, event models.CommandEvent) {
			s.setTitleCalls = append(s.setTitleCalls, event)
		},
		HandleClearTitle: func(ctx context.Context, event models.CommandEvent) {
			s.clearTitleCalls = append(s.clearTitleCalls, event)
		},
	}
}

func titleEvent(cmd, args string) models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   cmd,
		Args:      args,
	}
}

func TestSetTitlePipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "settitle")
	if !h.IsCustomTitle() {
		t.Fatal("settitle.yaml must be Kind == custom_title")
	}
	if !h.CustomTitleDirectionSet() {
		t.Fatal("settitle.yaml direction must be \"set\"")
	}
}

func TestClearTitlePipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "cleartitle")
	if !h.IsCustomTitle() {
		t.Fatal("cleartitle.yaml must be Kind == custom_title")
	}
	if h.CustomTitleDirectionSet() {
		t.Fatal("cleartitle.yaml direction must be \"clear\"")
	}
}

// TestExecuteCustomTitle_SetTitleCallsHandleSetTitle covers settitle.yaml
// end to end through ExecuteCustomTitle: HandleSetTitle must be called
// with the event untouched, HandleClearTitle must never fire, and no
// models.ActionRequest is ever published directly by the executor itself
// (the real handleSetTitleCommand does its own confirm/cleanup/audit
// internally — invisible to this spy, matching production).
func TestExecuteCustomTitle_SetTitleCallsHandleSetTitle(t *testing.T) {
	h := initEngineFor(t, "settitle")
	event := titleEvent("settitle", "@someone Senior Mod")
	event.TargetID = 4242

	spy := &spyTitleDeps{}
	result, err := executor.ExecuteCustomTitle(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteCustomTitle() = %+v, %v", result, err)
	}
	if len(spy.setTitleCalls) != 1 {
		t.Fatalf("expected exactly 1 HandleSetTitle call, got %d", len(spy.setTitleCalls))
	}
	if spy.setTitleCalls[0].Args != "@someone Senior Mod" {
		t.Fatalf("HandleSetTitle's event.Args = %q, want untouched %q", spy.setTitleCalls[0].Args, "@someone Senior Mod")
	}
	if len(spy.clearTitleCalls) != 0 {
		t.Fatal("HandleClearTitle must never fire for settitle.yaml")
	}
	if len(spy.published) != 0 || len(spy.bestEffort) != 0 {
		t.Fatal("ExecuteCustomTitle must never publish a models.ActionRequest directly")
	}
}

// TestExecuteCustomTitle_ClearTitleCallsHandleClearTitle covers
// cleartitle.yaml: the DIFFERENT real function (HandleClearTitle, not
// HandleSetTitle) fires.
func TestExecuteCustomTitle_ClearTitleCallsHandleClearTitle(t *testing.T) {
	h := initEngineFor(t, "cleartitle")
	event := titleEvent("cleartitle", "")
	event.TargetID = 4242

	spy := &spyTitleDeps{}
	result, err := executor.ExecuteCustomTitle(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("ExecuteCustomTitle() = %+v, %v", result, err)
	}
	if len(spy.clearTitleCalls) != 1 {
		t.Fatalf("expected exactly 1 HandleClearTitle call, got %d", len(spy.clearTitleCalls))
	}
	if len(spy.setTitleCalls) != 0 {
		t.Fatal("HandleSetTitle must never fire for cleartitle.yaml")
	}
}
