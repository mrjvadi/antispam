package dispatcher

import (
	"encoding/json"
	"testing"
)

// forwardcompat_test.go covers plan 017's Problem #10 ("مدل‌ها و
// inputguard باید فیلد ناشناخته را تحمل کنند... این تضمین امروز تست‌شده
// نیست" — models must tolerate unknown fields, otherwise every Bot API
// upgrade breaks parsing; untested today) and its own explicit test
// requirement ("تحمل فیلد ناشناخته... fixture با فیلد جعلی از «Bot API
// 11»"). This is a verification-only pass: json.Unmarshal already ignores
// object keys with no matching struct field by default (no call site in
// this codebase uses json.Decoder.DisallowUnknownFields — confirmed by
// grep before writing this test), so the property this test proves was
// already true; what was missing was proof, not a code fix. Parsing new
// Bot API 10.2 update *types* (reactions, boosts, polls, etc.) is
// deliberately NOT attempted here — that's real new dispatcher code
// (Plan 017 Phase A proper), a live-hot-path change that needs its own
// dedicated, carefully-reviewed pass, the same caution applied to Plan
// 011 Phase B this session.
func TestRawTelegramUpdate_UnmarshalToleratesUnknownFields(t *testing.T) {
	// Simulates a future Bot API version: every field this fixture uses is
	// real today, plus several fields/objects that don't exist in any
	// current struct — a fake per-message boost signal, a fake sender tag,
	// and an entirely new top-level update type this dispatcher has never
	// heard of, all invented for this test only.
	fixture := `{
		"update_id": 123456789,
		"message": {
			"message_id": 42,
			"from": {"id": 111, "is_bot": false, "first_name": "Test"},
			"chat": {"id": -100987654321, "type": "supergroup"},
			"date": 1735689600,
			"text": "hello from the future",
			"sender_boost_count": 7,
			"sender_tag": {"emoji": "🔥", "color": "red"},
			"is_from_offline": true
		},
		"future_reaction_update": {
			"chat": {"id": -100987654321},
			"message_id": 42,
			"new_reaction": [{"type": "emoji", "emoji": "👍"}]
		}
	}`

	var upd rawTelegramUpdate
	if err := json.Unmarshal([]byte(fixture), &upd); err != nil {
		t.Fatalf("unmarshal with unknown fields present: %v — every Bot API upgrade would break parsing", err)
	}

	if upd.UpdateID != 123456789 {
		t.Errorf("UpdateID = %d, want 123456789", upd.UpdateID)
	}
	if upd.Message == nil {
		t.Fatal("Message is nil — a known field's parsing was disrupted by unknown sibling fields")
	}
	if upd.Message.MessageID != 42 {
		t.Errorf("Message.MessageID = %d, want 42", upd.Message.MessageID)
	}
	if upd.Message.Chat.ID != -100987654321 {
		t.Errorf("Message.Chat.ID = %d, want -100987654321", upd.Message.Chat.ID)
	}
	if upd.Message.From == nil || upd.Message.From.ID != 111 {
		t.Errorf("Message.From = %+v, want ID 111", upd.Message.From)
	}
}

// TestRawMessage_UnmarshalToleratesUnknownNestedFields checks the same
// property one level deeper — an unrecognized object nested inside a
// known one (e.g. a hypothetical future media type attached to a message
// that already has a recognized field like Photo) must not break parsing
// of the sibling fields this dispatcher does recognize.
func TestRawMessage_UnmarshalToleratesUnknownNestedFields(t *testing.T) {
	fixture := `{
		"message_id": 7,
		"chat": {"id": -100111, "type": "group"},
		"date": 1735689600,
		"caption": "known field",
		"future_media_type": {
			"file_id": "AAA",
			"future_nested_field": {"a": 1, "b": [1, 2, 3]}
		}
	}`

	var m rawMessage
	if err := json.Unmarshal([]byte(fixture), &m); err != nil {
		t.Fatalf("unmarshal with an unrecognized nested object: %v", err)
	}
	if m.MessageID != 7 {
		t.Errorf("MessageID = %d, want 7", m.MessageID)
	}
	if m.Chat.ID != -100111 {
		t.Errorf("Chat.ID = %d, want -100111", m.Chat.ID)
	}
}
