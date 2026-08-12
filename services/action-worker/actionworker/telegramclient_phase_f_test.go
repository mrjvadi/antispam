package actionworker

import "testing"

// telegramclient_phase_f_test.go covers plan 038 (Plan 017 Phase F) —
// Forum/Topics, each method verified against real, independently-published
// API references before being built (see
// plans/038-forum-topics-api-coverage.md).

func TestCreateForumTopicResult_OptionalFieldsOmittedWhenZero(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if _, err := c.createForumTopicResult(t.Context(), -100123, "General Chat", 0, ""); err != nil {
		t.Fatalf("createForumTopicResult: %v", err)
	}
	if got := captured.Get("name"); got != "General Chat" {
		t.Errorf("name = %q", got)
	}
	if captured.Has("icon_color") || captured.Has("icon_custom_emoji_id") {
		t.Errorf("optional fields should be omitted when zero-valued: %v", captured)
	}
}

func TestCreateForumTopicResult_OptionalFieldsSentWhenSet(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if _, err := c.createForumTopicResult(t.Context(), -100123, "VIP", 7322096, "5368324170671202286"); err != nil {
		t.Fatalf("createForumTopicResult: %v", err)
	}
	if got := captured.Get("icon_color"); got != "7322096" {
		t.Errorf("icon_color = %q, want 7322096", got)
	}
	if got := captured.Get("icon_custom_emoji_id"); got != "5368324170671202286" {
		t.Errorf("icon_custom_emoji_id = %q", got)
	}
}

func TestEditForumTopic_EmptyNameIsMeaningfulNotOmitted(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.editForumTopic(t.Context(), -100123, 42, "", ""); err != nil {
		t.Fatalf("editForumTopic: %v", err)
	}
	if !captured.Has("name") {
		t.Error("name must be present (even empty) — Telegram documents this as 'keep current name', not 'omit the call'")
	}
	if got := captured.Get("message_thread_id"); got != "42" {
		t.Errorf("message_thread_id = %q, want 42", got)
	}
}

func TestEditForumTopic_SetsNameAndIcon(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.editForumTopic(t.Context(), -100123, 42, "New Name", "123"); err != nil {
		t.Fatalf("editForumTopic: %v", err)
	}
	if got := captured.Get("name"); got != "New Name" {
		t.Errorf("name = %q", got)
	}
	if got := captured.Get("icon_custom_emoji_id"); got != "123" {
		t.Errorf("icon_custom_emoji_id = %q", got)
	}
}

func TestCloseForumTopic(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.closeForumTopic(t.Context(), -100123, 42); err != nil {
		t.Fatalf("closeForumTopic: %v", err)
	}
	if got := captured.Get("message_thread_id"); got != "42" {
		t.Errorf("message_thread_id = %q, want 42", got)
	}
}

func TestReopenForumTopic(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.reopenForumTopic(t.Context(), -100123, 42); err != nil {
		t.Fatalf("reopenForumTopic: %v", err)
	}
	if got := captured.Get("chat_id"); got != "-100123" {
		t.Errorf("chat_id = %q", got)
	}
}

func TestDeleteForumTopic(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.deleteForumTopic(t.Context(), -100123, 42); err != nil {
		t.Fatalf("deleteForumTopic: %v", err)
	}
	if got := captured.Get("message_thread_id"); got != "42" {
		t.Errorf("message_thread_id = %q", got)
	}
}

func TestUnpinAllForumTopicMessages(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.unpinAllForumTopicMessages(t.Context(), -100123, 42); err != nil {
		t.Fatalf("unpinAllForumTopicMessages: %v", err)
	}
	if got := captured.Get("message_thread_id"); got != "42" {
		t.Errorf("message_thread_id = %q", got)
	}
}

func TestEditGeneralForumTopic(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.editGeneralForumTopic(t.Context(), -100123, "General"); err != nil {
		t.Fatalf("editGeneralForumTopic: %v", err)
	}
	if got := captured.Get("name"); got != "General" {
		t.Errorf("name = %q, want General", got)
	}
}

func TestCloseGeneralForumTopic(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.closeGeneralForumTopic(t.Context(), -100123); err != nil {
		t.Fatalf("closeGeneralForumTopic: %v", err)
	}
	if got := captured.Get("chat_id"); got != "-100123" {
		t.Errorf("chat_id = %q", got)
	}
}

func TestReopenGeneralForumTopic(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.reopenGeneralForumTopic(t.Context(), -100123); err != nil {
		t.Fatalf("reopenGeneralForumTopic: %v", err)
	}
	if got := captured.Get("chat_id"); got != "-100123" {
		t.Errorf("chat_id = %q", got)
	}
}

func TestHideGeneralForumTopic(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.hideGeneralForumTopic(t.Context(), -100123); err != nil {
		t.Fatalf("hideGeneralForumTopic: %v", err)
	}
	if got := captured.Get("chat_id"); got != "-100123" {
		t.Errorf("chat_id = %q", got)
	}
}

func TestUnhideGeneralForumTopic(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.unhideGeneralForumTopic(t.Context(), -100123); err != nil {
		t.Fatalf("unhideGeneralForumTopic: %v", err)
	}
	if got := captured.Get("chat_id"); got != "-100123" {
		t.Errorf("chat_id = %q", got)
	}
}

func TestUnpinAllGeneralForumTopicMessages(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.unpinAllGeneralForumTopicMessages(t.Context(), -100123); err != nil {
		t.Fatalf("unpinAllGeneralForumTopicMessages: %v", err)
	}
	if got := captured.Get("chat_id"); got != "-100123" {
		t.Errorf("chat_id = %q", got)
	}
}
