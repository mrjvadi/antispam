package actionworker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/telegramspec"
)

// telegramClientTestServer captures the last form-encoded request body a
// telegramClient sent, so tests can inspect the exact payload without a
// real Telegram API call.
func telegramClientTestServer(t *testing.T) (*telegramClient, *url.Values) {
	t.Helper()
	var captured url.Values

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("server: ParseForm: %v", err)
		}
		captured = r.Form
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	t.Cleanup(srv.Close)

	c := &telegramClient{
		token:      "test-token",
		apiBase:    srv.URL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
		log:        logger.Nop(),
	}
	return c, &captured
}

// allChatPermissionFlags is the complete, verified-against-Telegram's-own
// Bot API changelog set of 16 ChatPermissions fields (see restrictUser's
// own doc comment for the version-by-version trace) — the exact set plan
// 018 Phase 0 requires restrictUser to send explicitly.
var allChatPermissionFlags = []string{
	"can_send_messages", "can_send_audios", "can_send_documents", "can_send_photos",
	"can_send_videos", "can_send_video_notes", "can_send_voice_notes",
	"can_send_polls", "can_send_other_messages", "can_add_web_page_previews",
	"can_change_info", "can_invite_users", "can_pin_messages", "can_manage_topics",
	"can_edit_tag", "can_react_to_messages",
}

// TestAllChatPermissionFlags_MatchesVendoredSpec is plan 018 §Phase E's
// spec-conformance test — the one whose existence would have made the
// Phase 0 bug (a removed ChatPermissions field silently sent forever)
// impossible from the start. allChatPermissionFlags above is maintained by
// hand; shared/telegramspec.ChatPermissionsFields() is the vendored,
// separately-hash-pinned spec of record (shared/telegramspec/VERSION) —
// if the two ever diverge, this fails loudly instead of staying silent
// until the next live bug report.
func TestAllChatPermissionFlags_MatchesVendoredSpec(t *testing.T) {
	spec := telegramspec.ChatPermissionsFields()

	specSet := make(map[string]bool, len(spec))
	for _, f := range spec {
		specSet[f] = true
	}
	codeSet := make(map[string]bool, len(allChatPermissionFlags))
	for _, f := range allChatPermissionFlags {
		codeSet[f] = true
	}

	for _, f := range spec {
		if !codeSet[f] {
			t.Errorf("vendored spec has ChatPermissions field %q that restrictUser's hardcoded list does NOT send — a real capability is silently missing from every mute/unmute call", f)
		}
	}
	for _, f := range allChatPermissionFlags {
		if !specSet[f] {
			t.Errorf("restrictUser sends hardcoded field %q that the vendored spec does NOT list — this may be a field Telegram removed (exactly plan 018 Phase 0's bug), or the vendored spec needs updating", f)
		}
	}
}

func TestRestrictUser_SendsAll16PermissionFlags(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	if err := c.restrictUser(t.Context(), -100123, 456, 0, false, nil); err != nil {
		t.Fatalf("restrictUser: %v", err)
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
		if _, ok := perms[flag]; !ok {
			t.Errorf("missing permission flag %q — a muted user could still use whatever this flag controls", flag)
		}
	}

	// The specific bug this fix closes: can_send_media_messages is a Bot
	// API 6.5-removed field Telegram silently ignores. It must never be
	// sent again — its presence would be a regression back to the bug.
	if _, ok := perms["can_send_media_messages"]; ok {
		t.Error("payload still sends the removed can_send_media_messages field")
	}
}

func TestRestrictUser_MuteSetsEveryFlagFalse(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	if err := c.restrictUser(t.Context(), -100123, 456, 0, false /* unmute=false, i.e. mute */, nil); err != nil {
		t.Fatalf("restrictUser: %v", err)
	}

	var perms map[string]bool
	if err := json.Unmarshal([]byte(captured.Get("permissions")), &perms); err != nil {
		t.Fatalf("permissions is not valid JSON: %v", err)
	}
	for flag, v := range perms {
		if v {
			t.Errorf("mute: flag %q = true, want false — this flag would let a muted user act", flag)
		}
	}
}

func TestRestrictUser_UnmuteSetsEveryFlagTrue(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	if err := c.restrictUser(t.Context(), -100123, 456, 0, true /* unmute */, nil); err != nil {
		t.Fatalf("restrictUser: %v", err)
	}

	var perms map[string]bool
	if err := json.Unmarshal([]byte(captured.Get("permissions")), &perms); err != nil {
		t.Fatalf("permissions is not valid JSON: %v", err)
	}
	for flag, v := range perms {
		if !v {
			t.Errorf("unmute: flag %q = false, want true", flag)
		}
	}
}

// TestRestrictUser_UnmuteWithRestoreUsesGroupsOwnDefaults guards a real bug
// found 2026-08-15: unmuting a user used to always set every one of
// Telegram's 16 ChatPermissions flags to true, discarding whatever
// restrictive defaults the group actually configured (e.g. can_pin_messages
// off). When a captured groupsettings.ChatPermissionsSnapshot is available,
// restrictUser must send exactly those flags instead of the all-true
// fallback.
func TestRestrictUser_UnmuteWithRestoreUsesGroupsOwnDefaults(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	restore := &groupsettings.ChatPermissionsSnapshot{
		CanSendMessages: true,
		CanSendPhotos:   true,
		// Every other flag left at its zero value (false) — a plausible
		// real-world restrictive group default.
	}
	if err := c.restrictUser(t.Context(), -100123, 456, 0, true, restore); err != nil {
		t.Fatalf("restrictUser: %v", err)
	}

	var perms map[string]bool
	if err := json.Unmarshal([]byte(captured.Get("permissions")), &perms); err != nil {
		t.Fatalf("permissions is not valid JSON: %v", err)
	}
	if !perms["can_send_messages"] || !perms["can_send_photos"] {
		t.Errorf("expected can_send_messages and can_send_photos true, got %+v", perms)
	}
	if perms["can_pin_messages"] || perms["can_change_info"] {
		t.Errorf("expected the group's own (false) defaults to be preserved, not overridden to true: %+v", perms)
	}
}

func TestRestrictUser_SendsUseIndependentChatPermissions(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	if err := c.restrictUser(t.Context(), -100123, 456, 0, false, nil); err != nil {
		t.Fatalf("restrictUser: %v", err)
	}

	if got := captured.Get("use_independent_chat_permissions"); got != "true" {
		t.Errorf("use_independent_chat_permissions = %q, want %q", got, "true")
	}
}

// TestBanUser_UntilDateOnlyWhenPositive covers plan 018 §Phase A's native
// temporary ban: banChatMember must carry until_date only when the caller
// supplies one, letting Telegram itself auto-unban rather than needing a
// scheduler task.
func TestBanUser_UntilDateOnlyWhenPositive(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	if err := c.banUser(t.Context(), -100123, 456, 0, true); err != nil {
		t.Fatalf("banUser (permanent): %v", err)
	}
	if captured.Has("until_date") {
		t.Error("until_date must be omitted for a permanent ban (untilDate=0)")
	}

	if err := c.banUser(t.Context(), -100123, 456, 1700000000, true); err != nil {
		t.Fatalf("banUser (temporary): %v", err)
	}
	if got := captured.Get("until_date"); got != "1700000000" {
		t.Errorf("until_date = %q, want %q", got, "1700000000")
	}
}

// TestBanUser_RevokeMessagesIsPerCall covers plan 018 §Phase A's
// "revoke_messages per-policy به‌جای هاردکد" — the caller controls it, not
// a baked-in "true".
func TestBanUser_RevokeMessagesIsPerCall(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	if err := c.banUser(t.Context(), -100123, 456, 0, false); err != nil {
		t.Fatalf("banUser: %v", err)
	}
	if got := captured.Get("revoke_messages"); got != "false" {
		t.Errorf("revoke_messages = %q, want %q", got, "false")
	}

	if err := c.banUser(t.Context(), -100123, 456, 0, true); err != nil {
		t.Fatalf("banUser: %v", err)
	}
	if got := captured.Get("revoke_messages"); got != "true" {
		t.Errorf("revoke_messages = %q, want %q", got, "true")
	}
}

// TestSendMessageWithOptions covers plan 018 §Phase B's send-client
// capability additions — none of these fields are sent unless the caller
// explicitly asks for them.
func TestSendMessageWithOptions(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	t.Run("no options set — none of the new fields are sent", func(t *testing.T) {
		if _, err := c.sendMessageWithOptions(t.Context(), -100123, "hello", SendOptions{}); err != nil {
			t.Fatalf("sendMessageWithOptions: %v", err)
		}
		for _, field := range []string{"link_preview_options", "disable_notification", "reply_parameters", "receiver_user_id", "callback_query_id", "reply_markup"} {
			if captured.Has(field) {
				t.Errorf("field %q sent despite zero-value SendOptions", field)
			}
		}
	})

	t.Run("DisableLinkPreview", func(t *testing.T) {
		if _, err := c.sendMessageWithOptions(t.Context(), -100123, "hello", SendOptions{DisableLinkPreview: true}); err != nil {
			t.Fatalf("sendMessageWithOptions: %v", err)
		}
		if got := captured.Get("link_preview_options"); got != `{"is_disabled":true}` {
			t.Errorf("link_preview_options = %q, want %q", got, `{"is_disabled":true}`)
		}
	})

	t.Run("DisableNotification", func(t *testing.T) {
		if _, err := c.sendMessageWithOptions(t.Context(), -100123, "hello", SendOptions{DisableNotification: true}); err != nil {
			t.Fatalf("sendMessageWithOptions: %v", err)
		}
		if got := captured.Get("disable_notification"); got != "true" {
			t.Errorf("disable_notification = %q, want %q", got, "true")
		}
	})

	t.Run("ReplyToMessageID uses the modern reply_parameters object", func(t *testing.T) {
		if _, err := c.sendMessageWithOptions(t.Context(), -100123, "hello", SendOptions{ReplyToMessageID: 42}); err != nil {
			t.Fatalf("sendMessageWithOptions: %v", err)
		}
		if got := captured.Get("reply_parameters"); got != `{"message_id":42}` {
			t.Errorf("reply_parameters = %q, want %q", got, `{"message_id":42}`)
		}
		if captured.Has("reply_to_message_id") {
			t.Error("legacy reply_to_message_id must not be sent alongside the modern reply_parameters object")
		}
	})

	t.Run("ReceiverUserID and CallbackQueryID make the send ephemeral (Bot API 10.2)", func(t *testing.T) {
		if _, err := c.sendMessageWithOptions(t.Context(), -100123, "hello", SendOptions{
			ReceiverUserID:  555,
			CallbackQueryID: "cbq-abc",
		}); err != nil {
			t.Fatalf("sendMessageWithOptions: %v", err)
		}
		if got := captured.Get("receiver_user_id"); got != "555" {
			t.Errorf("receiver_user_id = %q, want %q", got, "555")
		}
		if got := captured.Get("callback_query_id"); got != "cbq-abc" {
			t.Errorf("callback_query_id = %q, want %q", got, "cbq-abc")
		}
	})

	t.Run("ReplyMarkup is passed through untouched", func(t *testing.T) {
		markup := `{"inline_keyboard":[[{"text":"ok","callback_data":"x"}]]}`
		if _, err := c.sendMessageWithOptions(t.Context(), -100123, "hello", SendOptions{ReplyMarkup: markup}); err != nil {
			t.Fatalf("sendMessageWithOptions: %v", err)
		}
		if got := captured.Get("reply_markup"); got != markup {
			t.Errorf("reply_markup = %q, want %q", got, markup)
		}
	})
}

func TestSendPhotoResultUsesModernReplyParameters(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	if _, err := c.sendPhotoResult(t.Context(), -100123, "photo-id", "caption", "", 42); err != nil {
		t.Fatalf("sendPhotoResult: %v", err)
	}
	if got := captured.Get("reply_parameters"); got != `{"message_id":42}` {
		t.Errorf("reply_parameters = %q, want %q", got, `{"message_id":42}`)
	}
	if captured.Has("reply_to_message_id") {
		t.Error("legacy reply_to_message_id must not be sent")
	}
}

func TestRestrictUser_UntilDateOnlyWhenPositive(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	if err := c.restrictUser(t.Context(), -100123, 456, 0, false, nil); err != nil {
		t.Fatalf("restrictUser: %v", err)
	}
	if captured.Has("until_date") {
		t.Error("until_date must be omitted for a permanent mute (untilDate=0)")
	}

	if err := c.restrictUser(t.Context(), -100123, 456, 1700000000, false, nil); err != nil {
		t.Fatalf("restrictUser: %v", err)
	}
	if got := captured.Get("until_date"); got != "1700000000" {
		t.Errorf("until_date = %q, want %q", got, "1700000000")
	}
}
