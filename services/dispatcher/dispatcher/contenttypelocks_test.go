package dispatcher

import (
	"context"
	"encoding/json"
	"testing"
)

// contenttypelocks_test.go covers plan 031 (Plan 017 Phase E sub-step 1):
// dice/venue/game/story/giveaway/checklist. Package dispatcher (in-package,
// not dispatcher_test) since routeMessage/rawMessage are unexported —
// matches this project's established convention (joingate_test.go,
// forwardcompat_test.go).

func TestRawMessage_UnmarshalsDiceVenueGameStoryGiveawayChecklist(t *testing.T) {
	fixture := `{
		"message_id": 1,
		"chat": {"id": -100123, "type": "supergroup"},
		"dice": {"emoji": "🎲", "value": 4},
		"venue": {"location": {"latitude": 1.0, "longitude": 2.0}, "title": "Cafe", "address": "Main St"},
		"game": {"title": "Chess", "description": "A game"},
		"story": {"chat": {"id": -100999, "type": "channel"}, "id": 5},
		"giveaway": {"chats": [], "winners_selection_date": 123, "winner_count": 1},
		"checklist": {"title": "Todo", "tasks": []}
	}`
	var m rawMessage
	if err := json.Unmarshal([]byte(fixture), &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m.Dice == nil {
		t.Error("Dice not parsed")
	}
	if m.Venue == nil {
		t.Error("Venue not parsed")
	}
	if m.Game == nil {
		t.Error("Game not parsed")
	}
	if m.Story == nil {
		t.Error("Story not parsed")
	}
	if m.Giveaway == nil {
		t.Error("Giveaway not parsed")
	}
	if m.Checklist == nil {
		t.Error("Checklist not parsed")
	}
}

func TestRawMessage_UnmarshalsGiveawayServiceMessageVariants(t *testing.T) {
	cases := []struct {
		name  string
		field string
	}{
		{"giveaway_created", `"giveaway_created": {}`},
		{"giveaway_winners", `"giveaway_winners": {"chat": {"id": -100123}, "giveaway_message_id": 1, "winners_selection_date": 1, "winner_count": 1, "winners": []}`},
		{"giveaway_completed", `"giveaway_completed": {"winner_count": 1}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fixture := `{"message_id":1,"chat":{"id":-100123,"type":"supergroup"},` + c.field + `}`
			var m rawMessage
			if err := json.Unmarshal([]byte(fixture), &m); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
		})
	}
}

func TestRawMessage_UnmarshalsChecklistServiceMessageVariants(t *testing.T) {
	cases := []struct {
		name  string
		field string
	}{
		{"checklist_tasks_done", `"checklist_tasks_done": {}`},
		{"checklist_tasks_added", `"checklist_tasks_added": {"tasks": []}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fixture := `{"message_id":1,"chat":{"id":-100123,"type":"supergroup"},` + c.field + `}`
			var m rawMessage
			if err := json.Unmarshal([]byte(fixture), &m); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
		})
	}
}

// TestRouteMessage_ContentTypeLocks_DoesNotPanicWithoutSettings proves each
// of the 6 new structural checks reaches its early return cleanly (nil
// error, no crash) when groupSettings is unavailable (nil settings store
// — noopDispatcher, matching joingate_test.go's own pattern) rather than
// ever reaching Publish: d.pub is nil here, so a bug that let one of these
// checks fall through to publishDelete would panic on a nil-pointer
// dereference instead of returning cleanly. Reaching the end of each
// subtest at all is the proof.
func TestRouteMessage_ContentTypeLocks_DoesNotPanicWithoutSettings(t *testing.T) {
	d := noopDispatcher(t)
	raw := json.RawMessage(`{}`)
	// From must be non-nil (routeMessage's very first check: "no user ->
	// skip" would otherwise return before ever reaching the new checks,
	// making the test vacuous) but Username must stay empty — a non-empty
	// Username makes routeMessage call d.redis.SetUsernameID, and
	// noopDispatcher's d.redis is nil, which would panic before reaching
	// this test's actual target code.
	sender := &rawUser{ID: 999}

	cases := []struct {
		name string
		m    *rawMessage
	}{
		{"dice", &rawMessage{MessageID: 1, From: sender, Chat: rawChat{ID: -100123, Type: "supergroup"}, Dice: &raw}},
		{"venue", &rawMessage{MessageID: 1, From: sender, Chat: rawChat{ID: -100123, Type: "supergroup"}, Venue: &raw}},
		{"game", &rawMessage{MessageID: 1, From: sender, Chat: rawChat{ID: -100123, Type: "supergroup"}, Game: &raw}},
		{"story", &rawMessage{MessageID: 1, From: sender, Chat: rawChat{ID: -100123, Type: "supergroup"}, Story: &raw}},
		{"giveaway", &rawMessage{MessageID: 1, From: sender, Chat: rawChat{ID: -100123, Type: "supergroup"}, Giveaway: &raw}},
		{"giveaway_created", &rawMessage{MessageID: 1, From: sender, Chat: rawChat{ID: -100123, Type: "supergroup"}, GiveawayCreated: &raw}},
		{"checklist", &rawMessage{MessageID: 1, From: sender, Chat: rawChat{ID: -100123, Type: "supergroup"}, Checklist: &raw}},
		{"checklist_tasks_done", &rawMessage{MessageID: 1, From: sender, Chat: rawChat{ID: -100123, Type: "supergroup"}, ChecklistTasksDone: &raw}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := d.routeMessage(context.Background(), 1, c.m, "test", observationKindCreated); err != nil {
				t.Fatalf("routeMessage returned an error, want nil: %v", err)
			}
		})
	}
}
