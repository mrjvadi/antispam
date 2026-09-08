package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/mrjvadi/antispamV2/shared/telegramapi"
)

// telegram.go: the small set of direct Bot-API calls this harness needs to
// demote/re-promote a real userbot account around each test — reusing
// shared/telegramapi.FetchJSON (the same client every other service's
// direct Bot-API call already goes through) rather than hand-rolling a
// second HTTP client. FetchJSON is GET-only, but Telegram's Bot API
// accepts every method — reads and writes alike — as a GET with query
// parameters, so promoteChatMember/setChatAdministratorCustomTitle work
// through it exactly like getChatMember does.
var httpClient = &http.Client{Timeout: 15 * time.Second}

// memberRights is the subset of getChatMember's response this harness
// actually needs to record and restore — enough to reconstruct an
// identical promoteChatMember call afterward, not a full mirror of every
// field Telegram returns.
type memberRights struct {
	Status              string `json:"status"`
	CanManageChat       bool   `json:"can_manage_chat"`
	CanDeleteMessages   bool   `json:"can_delete_messages"`
	CanInviteUsers      bool   `json:"can_invite_users"`
	CanRestrictMembers  bool   `json:"can_restrict_members"`
	CanPinMessages      bool   `json:"can_pin_messages"`
	CanManageVideoChats bool   `json:"can_manage_video_chats"`
	CanChangeInfo       bool   `json:"can_change_info"`
	CanPromoteMembers   bool   `json:"can_promote_members"`
	CustomTitle         string `json:"custom_title"`
}

func getChatMember(ctx context.Context, apiBase, token string, groupID, userID int64) (memberRights, error) {
	q := url.Values{}
	q.Set("chat_id", fmt.Sprintf("%d", groupID))
	q.Set("user_id", fmt.Sprintf("%d", userID))
	raw, err := telegramapi.FetchJSON(ctx, httpClient, apiBase, token, "getChatMember", q, 0)
	if err != nil {
		return memberRights{}, err
	}
	var m memberRights
	if err := json.Unmarshal(raw, &m); err != nil {
		return memberRights{}, fmt.Errorf("decode getChatMember: %w", err)
	}
	return m, nil
}

// promoteChatMember sets exactly the six moderation-relevant rights this
// harness ever touches — matching the fields memberRights records, so a
// recorded-then-replayed call reproduces the original grant exactly.
// can_change_info/can_promote_members are never granted (this project's
// fleet accounts never hold them — see jointolink.go's own doc comment on
// why neither could promote the other), so they're always sent false. The
// real "قفل"/"باز" chat-command battery (lockcycle.go) needs the
// commander to hold this project's own PermConfig capability, not a real
// Telegram right — see permissions.go's own doc comment for how that's
// granted instead (groupsettings.Store.AddAdmin, directly).
func promoteChatMember(ctx context.Context, apiBase, token string, groupID, userID int64, r memberRights) error {
	q := url.Values{}
	q.Set("chat_id", fmt.Sprintf("%d", groupID))
	q.Set("user_id", fmt.Sprintf("%d", userID))
	q.Set("can_manage_chat", boolStr(r.CanManageChat))
	q.Set("can_delete_messages", boolStr(r.CanDeleteMessages))
	q.Set("can_invite_users", boolStr(r.CanInviteUsers))
	q.Set("can_restrict_members", boolStr(r.CanRestrictMembers))
	q.Set("can_pin_messages", boolStr(r.CanPinMessages))
	q.Set("can_manage_video_chats", boolStr(r.CanManageVideoChats))
	q.Set("can_change_info", "false")
	q.Set("can_promote_members", "false")
	_, err := telegramapi.FetchJSON(ctx, httpClient, apiBase, token, "promoteChatMember", q, 0)
	return err
}

func demoteChatMember(ctx context.Context, apiBase, token string, groupID, userID int64) error {
	return promoteChatMember(ctx, apiBase, token, groupID, userID, memberRights{})
}

func setCustomTitle(ctx context.Context, apiBase, token string, groupID, userID int64, title string) error {
	if title == "" {
		return nil // Telegram rejects an empty custom_title on a non-admin; nothing to restore
	}
	q := url.Values{}
	q.Set("chat_id", fmt.Sprintf("%d", groupID))
	q.Set("user_id", fmt.Sprintf("%d", userID))
	q.Set("custom_title", title)
	_, err := telegramapi.FetchJSON(ctx, httpClient, apiBase, token, "setChatAdministratorCustomTitle", q, 0)
	return err
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
