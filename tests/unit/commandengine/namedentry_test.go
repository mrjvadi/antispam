// namedentry_test.go exercises notes.savenote/notes.clearnote and
// filters.savefilter/filters.stopfilter end to end — the "named_entry"
// shape this task (Phase 4) adds (see ban_test.go's own package doc
// comment for the general fake-Deps testing philosophy this file follows
// identically). A later task added moderation.allowmention/
// unallowmention/allowlink/unallowlink as a THIRD named_entry family
// ("mention"/"domain") — see executor/namedentry.go's own doc comment for
// why the "genuinely different shape" reasoning that originally left them
// unmigrated (Phase 3) turned out not to actually apply, and this file's
// own tables below for their coverage alongside note/filter.
//
// The real note/filter/allow-list logic (trigger/content parsing, the
// mongo/settings store call, confirmation text) lives entirely inside the
// real, unmodified cmdhandler.handleSaveNoteCommand/
// handleClearNoteCommand/handleSaveFilterCommand/handleStopFilterCommand/
// handleAllowMentionCommand/handleUnallowMentionCommand/
// handleAllowLinkCommand/handleUnallowLinkCommand — not reimplemented or
// re-tested here. This file proves executor.ExecuteNamedEntry's OWN
// dispatch: which real function it calls, for each migrated command,
// exactly like listmembership_test.go proves
// executor.ExecuteListMembership's own sequencing.
package commandengine_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/models"
)

type spyNamedEntryDeps struct {
	spyDeps

	saveNoteCalls       []models.CommandEvent
	clearNoteCalls      []models.CommandEvent
	saveFilterCalls     []models.CommandEvent
	stopFilterCalls     []models.CommandEvent
	allowMentionCalls   []models.CommandEvent
	unallowMentionCalls []models.CommandEvent
	allowLinkCalls      []models.CommandEvent
	unallowLinkCalls    []models.CommandEvent
}

func (s *spyNamedEntryDeps) deps() executor.NamedEntryDeps {
	return executor.NamedEntryDeps{
		Deps: s.spyDeps.deps(),
		HandleSaveNote: func(ctx context.Context, event models.CommandEvent) {
			s.saveNoteCalls = append(s.saveNoteCalls, event)
		},
		HandleClearNote: func(ctx context.Context, event models.CommandEvent) {
			s.clearNoteCalls = append(s.clearNoteCalls, event)
		},
		HandleSaveFilter: func(ctx context.Context, event models.CommandEvent) {
			s.saveFilterCalls = append(s.saveFilterCalls, event)
		},
		HandleStopFilter: func(ctx context.Context, event models.CommandEvent) {
			s.stopFilterCalls = append(s.stopFilterCalls, event)
		},
		HandleAllowMention: func(ctx context.Context, event models.CommandEvent) {
			s.allowMentionCalls = append(s.allowMentionCalls, event)
		},
		HandleUnallowMention: func(ctx context.Context, event models.CommandEvent) {
			s.unallowMentionCalls = append(s.unallowMentionCalls, event)
		},
		HandleAllowLink: func(ctx context.Context, event models.CommandEvent) {
			s.allowLinkCalls = append(s.allowLinkCalls, event)
		},
		HandleUnallowLink: func(ctx context.Context, event models.CommandEvent) {
			s.unallowLinkCalls = append(s.unallowLinkCalls, event)
		},
	}
}

func namedEntryEvent(cmd, args string) models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   cmd,
		Args:      args,
	}
}

func TestNamedEntryPipelines_ResolveThroughEngine(t *testing.T) {
	cases := []struct {
		legacyID  string
		entry     string
		wantAdd   bool
		wantEntry string
	}{
		{"save", "note", true, "note"},
		{"clearnote", "note", false, "note"},
		{"filter", "filter", true, "filter"},
		{"stop", "filter", false, "filter"},
		{"allowmention", "mention", true, "mention"},
		{"unallowmention", "mention", false, "mention"},
		{"allowlink", "domain", true, "domain"},
		{"unallowlink", "domain", false, "domain"},
	}
	for _, c := range cases {
		def := initEngineFor(t, commands.ID(c.legacyID))
		if !def.IsNamedEntry() {
			t.Errorf("legacy id %q: must be Kind == named_entry", c.legacyID)
			continue
		}
		if got := def.NamedEntryType(); got != c.wantEntry {
			t.Errorf("legacy id %q: NamedEntryType() = %q, want %q", c.legacyID, got, c.wantEntry)
		}
		if got := def.NamedEntryDirectionAdd(); got != c.wantAdd {
			t.Errorf("legacy id %q: NamedEntryDirectionAdd() = %v, want %v", c.legacyID, got, c.wantAdd)
		}
	}
}

// TestExecuteNamedEntry_DispatchesToTheRightRealFunction covers all eight
// commands end to end through ExecuteNamedEntry: exactly one HandleXxx
// field fires per command, with the event untouched, and no
// models.ActionRequest is ever published directly by the executor itself
// (every real cmdhandler function does its own reply/cleanup internally —
// invisible to this spy, matching production).
func TestExecuteNamedEntry_DispatchesToTheRightRealFunction(t *testing.T) {
	cases := []struct {
		legacyID string
		args     string
	}{
		{"save", "greeting hello there"},
		{"clearnote", "greeting"},
		{"filter", "badword"},
		{"stop", "badword"},
		{"allowmention", "@someuser"},
		{"unallowmention", "@someuser"},
		{"allowlink", "example.com"},
		{"unallowlink", "example.com"},
	}
	for _, c := range cases {
		t.Run(c.legacyID, func(t *testing.T) {
			def := initEngineFor(t, commands.ID(c.legacyID))
			event := namedEntryEvent(c.legacyID, c.args)

			spy := &spyNamedEntryDeps{}
			result, err := executor.ExecuteNamedEntry(context.Background(), spy.deps(), def, event)
			if err != nil || result.Deny != "" {
				t.Fatalf("ExecuteNamedEntry() = %+v, %v", result, err)
			}

			calls := map[string]int{
				"save":           len(spy.saveNoteCalls),
				"clearnote":      len(spy.clearNoteCalls),
				"filter":         len(spy.saveFilterCalls),
				"stop":           len(spy.stopFilterCalls),
				"allowmention":   len(spy.allowMentionCalls),
				"unallowmention": len(spy.unallowMentionCalls),
				"allowlink":      len(spy.allowLinkCalls),
				"unallowlink":    len(spy.unallowLinkCalls),
			}
			for id, n := range calls {
				if id == c.legacyID {
					if n != 1 {
						t.Errorf("expected exactly 1 call to the %s handler, got %d", id, n)
					}
				} else if n != 0 {
					t.Errorf("expected 0 calls to the %s handler, got %d", id, n)
				}
			}
			if len(spy.published) != 0 || len(spy.bestEffort) != 0 {
				t.Error("ExecuteNamedEntry must never publish a models.ActionRequest directly")
			}
		})
	}
}

// TestExecuteNamedEntry_UnknownEntryIsDenied proves the fail-closed
// contract for a Definition wired to an entry family this executor
// doesn't recognize — cannot happen through the real schema
// (enum-constrained to "note"/"filter"/"mention"/"domain" today) but
// exercised directly here for defense in depth, matching
// listmembership_test.go's own "unknown list" coverage.
func TestExecuteNamedEntry_UnknownEntryIsDenied(t *testing.T) {
	def := initEngineFor(t, "save")
	badDef := *def
	badDef.Execution.NamedEntry.Entry = "something_else"

	spy := &spyNamedEntryDeps{}
	result, err := executor.ExecuteNamedEntry(context.Background(), spy.deps(), &badDef, namedEntryEvent("save", "x y"))
	if err == nil {
		t.Fatal("expected an error for an unrecognized named_entry entry")
	}
	if result.Deny != executor.DenyUnknownAction {
		t.Fatalf("result.Deny = %q, want %q", result.Deny, executor.DenyUnknownAction)
	}
	if len(spy.saveNoteCalls) != 0 {
		t.Fatal("HandleSaveNote must never fire for an unrecognized entry")
	}
}
