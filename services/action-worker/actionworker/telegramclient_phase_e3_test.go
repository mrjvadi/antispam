package actionworker

import (
	"encoding/json"
	"testing"
)

// telegramclient_phase_e3_test.go covers plan 035 (Plan 017 Phase E,
// sub-step 3) — the media-send toolbox, each method verified against real,
// independently-published API references before being built (see
// plans/035-media-send-toolbox-api-coverage.md).

func TestSendDocumentResult(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if _, err := c.sendDocumentResult(t.Context(), -100123, "FILE_1", "a doc", ""); err != nil {
		t.Fatalf("sendDocumentResult: %v", err)
	}
	if got := captured.Get("document"); got != "FILE_1" {
		t.Errorf("document = %q, want FILE_1", got)
	}
	if got := captured.Get("caption"); got != "a doc" {
		t.Errorf("caption = %q", got)
	}
}

func TestSendVideoResult(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if _, err := c.sendVideoResult(t.Context(), -100123, "FILE_2", "", `{"inline_keyboard":[]}`); err != nil {
		t.Fatalf("sendVideoResult: %v", err)
	}
	if got := captured.Get("video"); got != "FILE_2" {
		t.Errorf("video = %q, want FILE_2", got)
	}
	if !captured.Has("reply_markup") {
		t.Error("reply_markup must be sent when non-empty")
	}
}

func TestSendAnimationResult(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if _, err := c.sendAnimationResult(t.Context(), -100123, "FILE_3", "caption", ""); err != nil {
		t.Fatalf("sendAnimationResult: %v", err)
	}
	if got := captured.Get("animation"); got != "FILE_3" {
		t.Errorf("animation = %q, want FILE_3", got)
	}
}

func TestSendVoiceResult(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if _, err := c.sendVoiceResult(t.Context(), -100123, "FILE_4", "caption", ""); err != nil {
		t.Fatalf("sendVoiceResult: %v", err)
	}
	if got := captured.Get("voice"); got != "FILE_4" {
		t.Errorf("voice = %q, want FILE_4", got)
	}
}

func TestSendStickerResult_NoCaptionField(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if _, err := c.sendStickerResult(t.Context(), -100123, "FILE_5", ""); err != nil {
		t.Fatalf("sendStickerResult: %v", err)
	}
	if got := captured.Get("sticker"); got != "FILE_5" {
		t.Errorf("sticker = %q, want FILE_5", got)
	}
	if captured.Has("caption") {
		t.Error("sendSticker has no caption parameter — must never be sent")
	}
}

func TestSendDiceResult_EmojiOmittedWhenEmpty(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if _, err := c.sendDiceResult(t.Context(), -100123, ""); err != nil {
		t.Fatalf("sendDiceResult: %v", err)
	}
	if captured.Has("emoji") {
		t.Error("emoji must be omitted when empty — let Telegram apply its own default")
	}
}

func TestSendDiceResult_EmojiSentWhenNonEmpty(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if _, err := c.sendDiceResult(t.Context(), -100123, "🎯"); err != nil {
		t.Fatalf("sendDiceResult: %v", err)
	}
	if got := captured.Get("emoji"); got != "🎯" {
		t.Errorf("emoji = %q, want 🎯", got)
	}
}

func TestSendPollResult_BuildsInputPollOptionArray(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if _, err := c.sendPollResult(t.Context(), -100123, "Pick one?", []string{"A", "B", "C"}, true, false); err != nil {
		t.Fatalf("sendPollResult: %v", err)
	}
	if got := captured.Get("question"); got != "Pick one?" {
		t.Errorf("question = %q", got)
	}
	var opts []map[string]string
	if err := json.Unmarshal([]byte(captured.Get("options")), &opts); err != nil {
		t.Fatalf("options is not valid JSON: %v", err)
	}
	if len(opts) != 3 || opts[0]["text"] != "A" || opts[1]["text"] != "B" || opts[2]["text"] != "C" {
		t.Errorf("opts = %+v, want [{text:A} {text:B} {text:C}]", opts)
	}
	if got := captured.Get("is_anonymous"); got != "true" {
		t.Errorf("is_anonymous = %q, want true", got)
	}
	if got := captured.Get("allows_multiple_answers"); got != "false" {
		t.Errorf("allows_multiple_answers = %q, want false", got)
	}
}

func TestStopPoll(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.stopPoll(t.Context(), -100123, 42); err != nil {
		t.Fatalf("stopPoll: %v", err)
	}
	if got := captured.Get("message_id"); got != "42" {
		t.Errorf("message_id = %q, want 42", got)
	}
}

func TestSendMediaGroupResult_BuildsInputMediaArray(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	items := []mediaGroupItem{
		{MediaType: "photo", FileID: "F1", Caption: "first"},
		{MediaType: "video", FileID: "F2"},
	}
	if _, err := c.sendMediaGroupResult(t.Context(), -100123, items); err != nil {
		t.Fatalf("sendMediaGroupResult: %v", err)
	}
	var media []map[string]string
	if err := json.Unmarshal([]byte(captured.Get("media")), &media); err != nil {
		t.Fatalf("media is not valid JSON: %v", err)
	}
	if len(media) != 2 {
		t.Fatalf("got %d media items, want 2", len(media))
	}
	if media[0]["type"] != "photo" || media[0]["media"] != "F1" || media[0]["caption"] != "first" {
		t.Errorf("media[0] = %+v", media[0])
	}
	if media[1]["type"] != "video" || media[1]["media"] != "F2" {
		t.Errorf("media[1] = %+v", media[1])
	}
}

func TestForwardMessageResult(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if _, err := c.forwardMessageResult(t.Context(), -100999, -100123, 42); err != nil {
		t.Fatalf("forwardMessageResult: %v", err)
	}
	if got := captured.Get("chat_id"); got != "-100999" {
		t.Errorf("chat_id = %q, want -100999 (destination)", got)
	}
	if got := captured.Get("from_chat_id"); got != "-100123" {
		t.Errorf("from_chat_id = %q, want -100123 (source)", got)
	}
	if got := captured.Get("message_id"); got != "42" {
		t.Errorf("message_id = %q, want 42", got)
	}
}
