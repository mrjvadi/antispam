package dispatcher

import (
	"context"
	"encoding/json"
	"testing"
)

// digiantilocks_test.go covers plan 089 Phase 1 (DigiAnti lock-parity
// batch): pin (dedicated toggle, split from BlockTelegramService),
// spoiler, animated sticker, edited message/media, reply, external reply.
// Same two-part shape as contenttypelocks_test.go: (1) the new raw fields
// actually unmarshal from Telegram's real JSON shape, (2) routeMessage
// reaches its early return cleanly (no panic, nil error) when
// groupSettings is unavailable, proving each new check is gated behind
// the same "ok &&" pattern as every existing structural lock rather than
// ever reaching a nil d.pub.

func TestRawMessage_UnmarshalsSpoilerAndExternalReply(t *testing.T) {
	fixture := `{
		"message_id": 1,
		"chat": {"id": -100123, "type": "supergroup"},
		"has_media_spoiler": true,
		"external_reply": {"origin": {"type": "user"}}
	}`
	var m rawMessage
	if err := json.Unmarshal([]byte(fixture), &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !m.HasMediaSpoiler {
		t.Error("HasMediaSpoiler not parsed")
	}
	if m.ExternalReply == nil {
		t.Error("ExternalReply not parsed")
	}
}

func TestIsAnimatedOrVideoSticker(t *testing.T) {
	tests := []struct {
		name string
		json string
		want bool
	}{
		{"static sticker", `{"file_id":"x","is_animated":false,"is_video":false}`, false},
		{"animated (TGS) sticker", `{"file_id":"x","is_animated":true,"is_video":false}`, true},
		{"video (WEBM) sticker", `{"file_id":"x","is_animated":false,"is_video":true}`, true},
		{"missing flags entirely", `{"file_id":"x"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := json.RawMessage(tt.json)
			if got := isAnimatedOrVideoSticker(&raw); got != tt.want {
				t.Errorf("isAnimatedOrVideoSticker(%s) = %v, want %v", tt.json, got, tt.want)
			}
		})
	}
	if isAnimatedOrVideoSticker(nil) {
		t.Error("nil sticker must not be treated as animated")
	}
}

func TestDetectMedia_DistinguishesAnimatedStickerFromPlainSticker(t *testing.T) {
	d := &Dispatcher{}

	plain := json.RawMessage(`{"file_id":"x","is_animated":false,"is_video":false}`)
	if got := d.detectMedia(&rawMessage{Sticker: &plain}); got != "sticker" {
		t.Errorf("plain sticker: detectMedia = %q, want %q", got, "sticker")
	}

	animated := json.RawMessage(`{"file_id":"x","is_animated":true,"is_video":false}`)
	if got := d.detectMedia(&rawMessage{Sticker: &animated}); got != "animated_sticker" {
		t.Errorf("animated sticker: detectMedia = %q, want %q", got, "animated_sticker")
	}

	video := json.RawMessage(`{"file_id":"x","is_animated":false,"is_video":true}`)
	if got := d.detectMedia(&rawMessage{Sticker: &video}); got != "animated_sticker" {
		t.Errorf("video sticker: detectMedia = %q, want %q", got, "animated_sticker")
	}
}

// TestRouteMessage_Plan089Locks_DoesNotPanicWithoutSettings — see
// contenttypelocks_test.go's own identically-named/shaped test for the
// full rationale (nil d.pub means a bug that let a check fall through to
// publishDelete would panic instead of returning cleanly).
func TestRouteMessage_Plan089Locks_DoesNotPanicWithoutSettings(t *testing.T) {
	d := noopDispatcher(t)
	extReply := json.RawMessage(`{}`)
	sender := &rawUser{ID: 999}
	chat := rawChat{ID: -100123, Type: "supergroup"}

	// "pin", "spoiler", and the two "edited_*" cases are deliberately not
	// covered here: each one falls through — when groupSettings is
	// unavailable (ok=false), exactly as it is in this harness — to an
	// unconditional publishChatAction/publishMedia/routeText call further
	// down routeMessage, none of which are new code from this plan. That
	// needs a real d.pub, same reason contenttypelocks_test.go's own
	// otherwise-exhaustive table never covered the equivalent paths either.
	// Only "reply"/"external_reply" reach routeMessage's final `return nil`
	// with no Publish call at all when their own settings-gated check is a
	// no-op, so only those two are safe to exercise with noopDispatcher.
	cases := []struct {
		name            string
		m               *rawMessage
		observationKind string
	}{
		{"reply", &rawMessage{MessageID: 1, From: sender, Chat: chat, ReplyToMessage: &rawReplyMessage{MessageID: 2}}, observationKindCreated},
		{"external_reply", &rawMessage{MessageID: 1, From: sender, Chat: chat, ExternalReply: &extReply}, observationKindCreated},
		// Plan 089 Phase 2 additions — same "reaches the final return nil
		// with no Publish call" shape as reply/external_reply above.
		{"anonymous_admin", &rawMessage{MessageID: 1, From: sender, Chat: chat, SenderChat: &rawChat{ID: -100999}}, observationKindCreated},
		{"guest_bot", &rawMessage{MessageID: 1, From: &rawUser{ID: 888, IsBot: true}, Chat: chat}, observationKindCreated},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := d.routeMessage(context.Background(), 1, c.m, "test", c.observationKind); err != nil {
				t.Fatalf("routeMessage returned an error, want nil: %v", err)
			}
		})
	}
}
