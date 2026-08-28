package dispatcher

import (
	"encoding/json"
	"testing"
)

// plan089phase2_test.go covers plan 089 Phase 2 (2026-08-16): guest bot,
// anonymous admin, forward-source parsing (فوروارد مجاز), and the
// caption_entities routing fix found while wiring it.

func TestForwardSourceIdentity(t *testing.T) {
	tests := []struct {
		name string
		json string
		want string
	}{
		{"channel with username", `{"type":"channel","chat":{"id":-100999,"type":"channel","username":"ournews"},"message_id":5}`, "@ournews"},
		{"channel without username falls back to id", `{"type":"channel","chat":{"id":-100999,"type":"channel"},"message_id":5}`, "-100999"},
		{"user origin has no source identity", `{"type":"user","sender_user":{"id":1,"is_bot":false,"first_name":"A"}}`, ""},
		{"hidden_user origin has no source identity", `{"type":"hidden_user","sender_user_name":"Someone"}`, ""},
		{"malformed json", `not json`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := json.RawMessage(tt.json)
			if got := forwardSourceIdentity(&raw); got != tt.want {
				t.Errorf("forwardSourceIdentity(%s) = %q, want %q", tt.json, got, tt.want)
			}
		})
	}
	if got := forwardSourceIdentity(nil); got != "" {
		t.Errorf("forwardSourceIdentity(nil) = %q, want \"\"", got)
	}
}

// TestForwardOriginType covers forwardOriginType (2026-08-29, "قفل
// فوروارد" mode picker) — the sibling to forwardSourceIdentity above that
// exposes the real Bot API 7.0+ MessageOrigin "type" discriminator for
// every one of Telegram's four real origin types (confirmed against
// core.telegram.org/bots/api#messageorigin), not just "channel".
func TestForwardOriginType(t *testing.T) {
	tests := []struct {
		name string
		json string
		want string
	}{
		{"channel origin", `{"type":"channel","chat":{"id":-100999,"type":"channel","username":"ournews"},"message_id":5}`, "channel"},
		{"user origin", `{"type":"user","sender_user":{"id":1,"is_bot":false,"first_name":"A"}}`, "user"},
		{"hidden_user origin", `{"type":"hidden_user","sender_user_name":"Someone"}`, "hidden_user"},
		{"chat origin", `{"type":"chat","sender_chat":{"id":-100123,"type":"supergroup","title":"Group"}}`, "chat"},
		{"malformed json", `not json`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := json.RawMessage(tt.json)
			if got := forwardOriginType(&raw); got != tt.want {
				t.Errorf("forwardOriginType(%s) = %q, want %q", tt.json, got, tt.want)
			}
		})
	}
	if got := forwardOriginType(nil); got != "" {
		t.Errorf("forwardOriginType(nil) = %q, want \"\"", got)
	}
}

func TestRawMessage_UnmarshalsCaptionEntitiesAndSenderChat(t *testing.T) {
	fixture := `{
		"message_id": 1,
		"chat": {"id": -100123, "type": "supergroup"},
		"caption_entities": [{"type": "bold", "offset": 0, "length": 5}],
		"sender_chat": {"id": -100123, "type": "supergroup", "title": "Group"}
	}`
	var m rawMessage
	if err := json.Unmarshal([]byte(fixture), &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(m.CaptionEntities) != 1 || m.CaptionEntities[0].Type != "bold" {
		t.Errorf("CaptionEntities not parsed correctly: %+v", m.CaptionEntities)
	}
	if m.SenderChat == nil || m.SenderChat.ID != -100123 {
		t.Errorf("SenderChat not parsed correctly: %+v", m.SenderChat)
	}
}

// TestEntitiesForText guards the real bug found while wiring plan 089
// Phase 2's entity-based content locks: every entity-based rule
// (MentionRule, and now numbers/code/bold/italic/plain-text) always used
// m.Entities, even when routing m.Caption — a captioned media message's
// own formatting lives in caption_entities, a completely separate list
// Telegram sends. This was silently blind (or wrong) for every captioned
// media message until this fix.
func TestEntitiesForText(t *testing.T) {
	m := &rawMessage{
		Text:            "plain text",
		Entities:        []rawEntity{{Type: "bold", Offset: 0, Length: 5}},
		Caption:         "a caption",
		CaptionEntities: []rawEntity{{Type: "italic", Offset: 0, Length: 1}},
	}

	t.Run("routing m.Text selects m.Entities", func(t *testing.T) {
		got := entitiesForText(m, m.Text)
		if len(got) != 1 || got[0].Type != "bold" {
			t.Errorf("got %+v, want m.Entities (bold)", got)
		}
	})

	t.Run("routing m.Caption selects m.CaptionEntities", func(t *testing.T) {
		got := entitiesForText(m, m.Caption)
		if len(got) != 1 || got[0].Type != "italic" {
			t.Errorf("got %+v, want m.CaptionEntities (italic)", got)
		}
	})

	t.Run("no caption on this message: always m.Entities", func(t *testing.T) {
		noCaption := &rawMessage{Text: "hi", Entities: []rawEntity{{Type: "url", Offset: 0, Length: 2}}}
		got := entitiesForText(noCaption, noCaption.Text)
		if len(got) != 1 || got[0].Type != "url" {
			t.Errorf("got %+v, want m.Entities (url)", got)
		}
	})
}
