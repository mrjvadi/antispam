package integration_test

import (
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// notes_filters_test.go covers plan 004's notes + filters storage half.
// Notes are unaffected by the drift noted in exemptions_test.go — still a
// standalone shared/mongostore collection (group_notes), exactly as the
// plan describes. Filters moved into the group's own settings document
// (shared/groupsettings/filters.go), same relocation as exemptions —
// tested against the real current location here.

func TestNoteStorage(t *testing.T) {
	mongo := mongostoreForIntegration(t)
	ctx := t.Context()
	groupID := -(time.Now().UnixNano() % 1_000_000_000) - 1

	t.Run("absent trigger", func(t *testing.T) {
		content, found, err := mongo.GetNote(ctx, groupID, "greeting")
		if err != nil {
			t.Fatalf("GetNote: %v", err)
		}
		if found || content != "" {
			t.Fatalf("got (%q, %v), want (\"\", false) for a never-saved trigger", content, found)
		}
	})

	t.Run("save then get", func(t *testing.T) {
		if err := mongo.SaveNote(ctx, groupID, "greeting", "hello there", 111); err != nil {
			t.Fatalf("SaveNote: %v", err)
		}
		content, found, err := mongo.GetNote(ctx, groupID, "greeting")
		if err != nil {
			t.Fatalf("GetNote: %v", err)
		}
		if !found || content != "hello there" {
			t.Fatalf("got (%q, %v), want (\"hello there\", true)", content, found)
		}
	})

	t.Run("saving the same trigger twice overwrites, not duplicates", func(t *testing.T) {
		if err := mongo.SaveNote(ctx, groupID, "greeting", "second value", 111); err != nil {
			t.Fatalf("SaveNote (2nd): %v", err)
		}
		notes, err := mongo.ListNotes(ctx, groupID)
		if err != nil {
			t.Fatalf("ListNotes: %v", err)
		}
		if len(notes) != 1 {
			t.Fatalf("ListNotes returned %d notes, want 1 (upsert must overwrite, not duplicate)", len(notes))
		}
		if notes[0].Content != "second value" {
			t.Fatalf("content = %q, want %q", notes[0].Content, "second value")
		}
	})

	t.Run("trigger normalization: saved with padding/case, retrieved lowercase-trimmed", func(t *testing.T) {
		if err := mongo.SaveNote(ctx, groupID, "  HELLO  ", "normalized", 111); err != nil {
			t.Fatalf("SaveNote: %v", err)
		}
		content, found, err := mongo.GetNote(ctx, groupID, "hello")
		if err != nil {
			t.Fatalf("GetNote: %v", err)
		}
		if !found || content != "normalized" {
			t.Fatalf("got (%q, %v), want (\"normalized\", true) — trigger must be normalized on save", content, found)
		}
	})

	t.Run("delete then get reports absent", func(t *testing.T) {
		if err := mongo.DeleteNote(ctx, groupID, "greeting"); err != nil {
			t.Fatalf("DeleteNote: %v", err)
		}
		_, found, err := mongo.GetNote(ctx, groupID, "greeting")
		if err != nil {
			t.Fatalf("GetNote: %v", err)
		}
		if found {
			t.Fatal("note still found after DeleteNote")
		}
	})
}

// TestFilterStorage covers the group-settings-backed filter store
// (shared/groupsettings/filters.go) — SaveFilter/DeleteFilter/ListFilters
// and, critically, that filters configured in one group never leak into
// another (same class of bug the exemptions scoping test guards against).
func TestFilterStorage(t *testing.T) {
	mongo := mongostoreForIntegration(t)
	settings := groupsettings.New(mongo, nil, time.Minute, logger.Nop())
	ctx := t.Context()

	base := time.Now().UnixNano()
	groupA := -(base % 1_000_000_000) - 3
	groupB := -(base % 1_000_000_000) - 4

	t.Run("save then list, trigger lowercased", func(t *testing.T) {
		if _, _, err := settings.SaveFilter(ctx, groupA, "  SPAM  ", 111); err != nil {
			t.Fatalf("SaveFilter: %v", err)
		}
		list, err := settings.ListFilters(ctx, groupA)
		if err != nil {
			t.Fatalf("ListFilters: %v", err)
		}
		if len(list) != 1 || list[0].Trigger != "spam" {
			t.Fatalf("got %+v, want one entry with trigger %q", list, "spam")
		}
	})

	t.Run("group scoping: a filter in group A must not appear in group B", func(t *testing.T) {
		list, err := settings.ListFilters(ctx, groupB)
		if err != nil {
			t.Fatalf("ListFilters(groupB): %v", err)
		}
		if len(list) != 0 {
			t.Fatalf("a filter saved in group A leaked into group B: %+v", list)
		}
	})

	t.Run("delete removes it", func(t *testing.T) {
		if _, err := settings.DeleteFilter(ctx, groupA, "spam"); err != nil {
			t.Fatalf("DeleteFilter: %v", err)
		}
		list, err := settings.ListFilters(ctx, groupA)
		if err != nil {
			t.Fatalf("ListFilters: %v", err)
		}
		if len(list) != 0 {
			t.Fatalf("filter still present after DeleteFilter: %+v", list)
		}
	})
}
