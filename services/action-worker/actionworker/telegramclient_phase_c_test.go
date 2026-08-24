package actionworker

import (
	"encoding/json"
	"testing"
)

// telegramclient_phase_c_test.go covers plan 017 Phase C's moderation
// toolbox additions — every method here verified against real,
// independently-published API references before being built (see
// CHANGELOG for the verification trail).

func TestSetChatPermissions_SendsAll16FlagsAndIndependentPermissions(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	if err := c.setChatPermissions(t.Context(), -100123, false, nil); err != nil {
		t.Fatalf("setChatPermissions: %v", err)
	}

	raw := captured.Get("permissions")
	if raw == "" {
		t.Fatal("no permissions field in the request")
	}
	var perms map[string]bool
	if err := json.Unmarshal([]byte(raw), &perms); err != nil {
		t.Fatalf("permissions is not valid JSON: %v (%q)", err, raw)
	}
	if len(perms) != len(allChatPermissionFlags) {
		t.Errorf("got %d permission keys, want %d: %v", len(perms), len(allChatPermissionFlags), perms)
	}
	for _, flag := range allChatPermissionFlags {
		if v, ok := perms[flag]; !ok || v {
			t.Errorf("flag %q = %v, ok=%v — want false (locking the group)", flag, v, ok)
		}
	}
	if _, ok := perms["can_send_media_messages"]; ok {
		t.Error("payload still sends the removed can_send_media_messages field — the exact plan 018 Phase 0 bug, now also present in setChatPermissions")
	}
	if captured.Get("use_independent_chat_permissions") != "true" {
		t.Error("expected use_independent_chat_permissions=true")
	}
}

func TestSetChatPermissions_OpenSetsEveryFlagTrue(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	if err := c.setChatPermissions(t.Context(), -100123, true, nil); err != nil {
		t.Fatalf("setChatPermissions: %v", err)
	}

	var perms map[string]bool
	if err := json.Unmarshal([]byte(captured.Get("permissions")), &perms); err != nil {
		t.Fatalf("permissions is not valid JSON: %v", err)
	}
	for flag, v := range perms {
		if !v {
			t.Errorf("unlock: flag %q = false, want true", flag)
		}
	}
}

func TestBanChatSenderChat(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.banChatSenderChat(t.Context(), -100123, -100999); err != nil {
		t.Fatalf("banChatSenderChat: %v", err)
	}
	if got := captured.Get("chat_id"); got != "-100123" {
		t.Errorf("chat_id = %q, want -100123", got)
	}
	if got := captured.Get("sender_chat_id"); got != "-100999" {
		t.Errorf("sender_chat_id = %q, want -100999", got)
	}
}

func TestUnbanChatSenderChat(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.unbanChatSenderChat(t.Context(), -100123, -100999); err != nil {
		t.Fatalf("unbanChatSenderChat: %v", err)
	}
	if got := captured.Get("sender_chat_id"); got != "-100999" {
		t.Errorf("sender_chat_id = %q, want -100999", got)
	}
}

func TestDeleteMessageReaction_OptionalFieldsOmittedWhenZero(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.deleteMessageReaction(t.Context(), -100123, 42, 0, 0); err != nil {
		t.Fatalf("deleteMessageReaction: %v", err)
	}
	if captured.Has("user_id") {
		t.Error("user_id must be omitted when 0")
	}
	if captured.Has("actor_chat_id") {
		t.Error("actor_chat_id must be omitted when 0")
	}
}

func TestDeleteMessageReaction_UserIDSentWhenNonzero(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.deleteMessageReaction(t.Context(), -100123, 42, 555, 0); err != nil {
		t.Fatalf("deleteMessageReaction: %v", err)
	}
	if got := captured.Get("user_id"); got != "555" {
		t.Errorf("user_id = %q, want 555", got)
	}
	if captured.Has("actor_chat_id") {
		t.Error("actor_chat_id must be omitted when 0")
	}
}

func TestDeleteMessageReaction_ActorChatIDSentWhenNonzero(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.deleteMessageReaction(t.Context(), -100123, 42, 0, -100999); err != nil {
		t.Fatalf("deleteMessageReaction: %v", err)
	}
	if got := captured.Get("actor_chat_id"); got != "-100999" {
		t.Errorf("actor_chat_id = %q, want -100999", got)
	}
	if captured.Has("user_id") {
		t.Error("user_id must be omitted when 0")
	}
}

func TestDeleteAllMessageReactions(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.deleteAllMessageReactions(t.Context(), -100123, 555, 0); err != nil {
		t.Fatalf("deleteAllMessageReactions: %v", err)
	}
	if got := captured.Get("chat_id"); got != "-100123" {
		t.Errorf("chat_id = %q, want -100123", got)
	}
	if got := captured.Get("user_id"); got != "555" {
		t.Errorf("user_id = %q, want 555", got)
	}
	if captured.Has("actor_chat_id") {
		t.Error("actor_chat_id must be omitted when 0")
	}
}

func TestSetMessageReaction_WithEmoji(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.setMessageReaction(t.Context(), -100123, 42, "👍"); err != nil {
		t.Fatalf("setMessageReaction: %v", err)
	}
	raw := captured.Get("reaction")
	if raw == "" {
		t.Fatal("no reaction field in the request")
	}
	var reactions []map[string]string
	if err := json.Unmarshal([]byte(raw), &reactions); err != nil {
		t.Fatalf("reaction is not valid JSON: %v (%q)", err, raw)
	}
	if len(reactions) != 1 || reactions[0]["type"] != "emoji" || reactions[0]["emoji"] != "👍" {
		t.Errorf("reactions = %+v, want one emoji reaction of 👍", reactions)
	}
}

func TestSetMessageReaction_EmptyEmojiOmitsReactionField(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.setMessageReaction(t.Context(), -100123, 42, ""); err != nil {
		t.Fatalf("setMessageReaction: %v", err)
	}
	if captured.Has("reaction") {
		t.Error("reaction field must be omitted (clears the bot's own reaction) when emoji is empty")
	}
}

func TestSetChatAdministratorCustomTitle(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.setChatAdministratorCustomTitle(t.Context(), -100123, 555, "Chief Mod"); err != nil {
		t.Fatalf("setChatAdministratorCustomTitle: %v", err)
	}
	if got := captured.Get("custom_title"); got != "Chief Mod" {
		t.Errorf("custom_title = %q, want %q", got, "Chief Mod")
	}
}

func TestSetChatMemberTag(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.setChatMemberTag(t.Context(), -100123, 555, "VIP"); err != nil {
		t.Fatalf("setChatMemberTag: %v", err)
	}
	if got := captured.Get("tag"); got != "VIP" {
		t.Errorf("tag = %q, want %q", got, "VIP")
	}
}

func TestSetChatMemberTag_EmptyTagClearsIt(t *testing.T) {
	c, captured := telegramClientTestServer(t)
	if err := c.setChatMemberTag(t.Context(), -100123, 555, ""); err != nil {
		t.Fatalf("setChatMemberTag: %v", err)
	}
	if !captured.Has("tag") || captured.Get("tag") != "" {
		t.Errorf("tag = %q (present=%v), want present and empty", captured.Get("tag"), captured.Has("tag"))
	}
}
