package actionworker

import (
	"encoding/json"
	"testing"
)

// telegramclient_phase_e2_test.go covers plan 033 (Plan 017 Phase E,
// sub-step 2) — message-edit and chat-profile methods, each verified
// against real, independently-published API references before being
// built (see plans/033-message-edit-chat-profile-api-coverage.md).

func TestEditMessageCaption_WithReplyMarkup(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.editMessageCaption(t.Context(), -100123, 42, "new caption", `{"inline_keyboard":[]}`); err != nil {
		t.Fatalf("editMessageCaption: %v", err)
	}
	if got := captured.Get("chat_id"); got != "-100123" {
		t.Errorf("chat_id = %q, want -100123", got)
	}
	if got := captured.Get("message_id"); got != "42" {
		t.Errorf("message_id = %q, want 42", got)
	}
	if got := captured.Get("caption"); got != "new caption" {
		t.Errorf("caption = %q, want %q", got, "new caption")
	}
	if !captured.Has("reply_markup") {
		t.Error("reply_markup must be sent when non-empty")
	}
}

func TestEditMessageCaption_EmptyReplyMarkupOmitted(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.editMessageCaption(t.Context(), -100123, 42, "caption", ""); err != nil {
		t.Fatalf("editMessageCaption: %v", err)
	}
	if captured.Has("reply_markup") {
		t.Error("reply_markup must be omitted when empty")
	}
}

func TestEditMessageReplyMarkup_AlwaysSendsField_EvenEmpty(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.editMessageReplyMarkup(t.Context(), -100123, 42, ""); err != nil {
		t.Fatalf("editMessageReplyMarkup: %v", err)
	}
	if !captured.Has("reply_markup") {
		t.Error("reply_markup must be present (even empty) — this is how Telegram clears a keyboard, not an omit-when-empty field")
	}
	if got := captured.Get("reply_markup"); got != "" {
		t.Errorf("reply_markup = %q, want empty string", got)
	}
}

func TestEditMessageReplyMarkup_NonEmpty(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.editMessageReplyMarkup(t.Context(), -100123, 42, `{"inline_keyboard":[]}`); err != nil {
		t.Fatalf("editMessageReplyMarkup: %v", err)
	}
	if got := captured.Get("reply_markup"); got != `{"inline_keyboard":[]}` {
		t.Errorf("reply_markup = %q", got)
	}
}

func TestEditMessageMedia_BuildsInputMediaJSON(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.editMessageMedia(t.Context(), -100123, 42, "photo", "FILE_ID_1", "a caption", ""); err != nil {
		t.Fatalf("editMessageMedia: %v", err)
	}
	raw := captured.Get("media")
	if raw == "" {
		t.Fatal("no media field in the request")
	}
	var media map[string]string
	if err := json.Unmarshal([]byte(raw), &media); err != nil {
		t.Fatalf("media is not valid JSON: %v (%q)", err, raw)
	}
	if media["type"] != "photo" || media["media"] != "FILE_ID_1" || media["caption"] != "a caption" || media["parse_mode"] != "HTML" {
		t.Errorf("media = %+v, unexpected shape", media)
	}
	if captured.Has("reply_markup") {
		t.Error("reply_markup must be omitted when empty")
	}
}

func TestEditMessageMedia_WithReplyMarkup(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.editMessageMedia(t.Context(), -100123, 42, "video", "FILE_ID_2", "", `{"inline_keyboard":[]}`); err != nil {
		t.Fatalf("editMessageMedia: %v", err)
	}
	if !captured.Has("reply_markup") {
		t.Error("reply_markup must be sent when non-empty")
	}
}

func TestSetChatTitle(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.setChatTitle(t.Context(), -100123, "New Title"); err != nil {
		t.Fatalf("setChatTitle: %v", err)
	}
	if got := captured.Get("title"); got != "New Title" {
		t.Errorf("title = %q, want %q", got, "New Title")
	}
}

func TestSetChatDescription_NonEmpty(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.setChatDescription(t.Context(), -100123, "A group about things."); err != nil {
		t.Fatalf("setChatDescription: %v", err)
	}
	if got := captured.Get("description"); got != "A group about things." {
		t.Errorf("description = %q", got)
	}
}

func TestSetChatDescription_EmptyStillSendsField(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.setChatDescription(t.Context(), -100123, ""); err != nil {
		t.Fatalf("setChatDescription: %v", err)
	}
	if !captured.Has("description") {
		t.Error("description must be present (even empty) — this is how Telegram clears it")
	}
}

func TestSetChatStickerSet(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.setChatStickerSet(t.Context(), -100123, "MyGroupStickers"); err != nil {
		t.Fatalf("setChatStickerSet: %v", err)
	}
	if got := captured.Get("sticker_set_name"); got != "MyGroupStickers" {
		t.Errorf("sticker_set_name = %q, want %q", got, "MyGroupStickers")
	}
}

func TestDeleteChatStickerSet(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.deleteChatStickerSet(t.Context(), -100123); err != nil {
		t.Fatalf("deleteChatStickerSet: %v", err)
	}
	if got := captured.Get("chat_id"); got != "-100123" {
		t.Errorf("chat_id = %q, want -100123", got)
	}
}

func TestSendChatAction(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.sendChatAction(t.Context(), -100123, "typing"); err != nil {
		t.Fatalf("sendChatAction: %v", err)
	}
	if got := captured.Get("action"); got != "typing" {
		t.Errorf("action = %q, want typing", got)
	}
}

func TestCopyMessage_ReturnsNewMessageID(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	// telegramClientTestServer's stub always answers {"ok":true,"result":true},
	// so a real numeric message_id can't be asserted here — this test covers
	// the request shape (source/destination/message_id params), matching
	// every other *Result method's existing test coverage in this package.
	if _, err := c.copyMessage(t.Context(), -100999, -100123, 42); err != nil {
		t.Fatalf("copyMessage: %v", err)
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
