package actionworker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/redact"
	"github.com/mrjvadi/antispamV2/shared/telegramapi"
)

// telegramClient is a thin wrapper around the Telegram Bot API for one bot
// token — every moderation action action-worker executes goes through it.
type telegramClient struct {
	token      string
	httpClient *http.Client
	apiBase    string
	cachedID   int64
	log        *logger.Logger
	// cachedCanReadAllGroupMessagesKnown/cachedCanReadAllGroupMessages cache
	// getMe's own can_read_all_group_messages field alongside cachedID —
	// captured from the exact same getMe round trip botID() already makes,
	// not a new API call (plan 011 §4.3, plan 051: bot visibility facts).
	// See canReadAllGroupMessages() near the end of this file.
	cachedCanReadAllGroupMessagesKnown bool
	cachedCanReadAllGroupMessages      bool
}

type telegramError struct {
	Code        int
	Description string
	RetryAfter  int
}

func (e *telegramError) Error() string {
	return fmt.Sprintf("telegram %d: %s", e.Code, e.Description)
}

func newTelegramClient(token string, log *logger.Logger) *telegramClient {
	base := telegramapi.DefaultAPIBase()
	return &telegramClient{
		token:      token,
		apiBase:    fmt.Sprintf("%s/bot%s", base, token),
		httpClient: &http.Client{Timeout: 15 * time.Second},
		log:        log,
	}
}

// botID calls getMe once and caches the result.
func (c *telegramClient) botID() int64 {
	if c.cachedID != 0 {
		return c.cachedID
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resp, err := c.get(ctx, "getMe")
	if err != nil {
		c.log.Warn("getMe failed", logger.Error(err))
		return 0
	}
	var result struct {
		ID int64 `json:"id"`
		// CanReadAllGroupMessages is only ever present on getMe's own User
		// object (verified against GramIO's and aiogram's getMe/User docs —
		// see plan 051's CHANGELOG entry) — captured here, from this same
		// call, rather than adding a second API round trip just for it.
		CanReadAllGroupMessages bool `json:"can_read_all_group_messages"`
	}
	if err := json.Unmarshal(resp, &result); err != nil {
		return 0
	}
	c.cachedCanReadAllGroupMessages = result.CanReadAllGroupMessages
	c.cachedCanReadAllGroupMessagesKnown = true
	c.cachedID = result.ID
	return c.cachedID
}

// unmarshalMessageID extracts a Telegram API response's message_id — the
// shared shape behind every sendXResult/copyMessage-style method in this
// file (~15 call sites) that used to discard json.Unmarshal's error
// entirely (2026-08-10 audit fix). Still always returns 0 on failure
// rather than propagating the error, matching every caller's existing
// "nil error, zero id means something's wrong" contract (already
// fail-closed further downstream — execute()'s own zero-message-id
// check) — the only change is a genuine parse failure now leaves a log
// trace instead of being silently indistinguishable from Telegram
// returning no message at all.
func (c *telegramClient) unmarshalMessageID(result json.RawMessage) int64 {
	msgID, _ := c.unmarshalSentIDs(result)
	return msgID
}

// unmarshalSentIDs reads both identifiers a send can come back with.
//
// An ephemeral send returns a Message whose message_id is **0** — the Bot
// API documents message_id as "Unique message identifier inside this
// chat; 0 for ephemeral messages" — and carries the real handle in
// ephemeral_message_id instead. They are separate id spaces, and an
// ephemeral id "may be reused for another ephemeral message after the
// message is deleted or expires," so the two must never be conflated: a
// deleteMessage(chat_id, ephemeral_id) would delete some unrelated
// message that happens to hold that number.
//
// This is why the caller checks the right one. Before this split, a
// successful ephemeral send looked exactly like a failed normal send
// (message_id 0), so worker.go returned errSendReturnedNoMessageID and
// NATS redelivered — the offender would have been warned again on every
// retry. Latent since the ephemeral capability was added in plan 018
// §Phase D; it could only surface once a producer actually set
// ReceiverUserID, which first happened 2026-08-21.
func (c *telegramClient) unmarshalSentIDs(result json.RawMessage) (messageID, ephemeralID int64) {
	var sent struct {
		MessageID          int64 `json:"message_id"`
		EphemeralMessageID int64 `json:"ephemeral_message_id"`
	}
	if err := json.Unmarshal(result, &sent); err != nil {
		c.log.Warn("unmarshal message_id failed", logger.Error(err))
		return 0, 0
	}
	return sent.MessageID, sent.EphemeralMessageID
}

func (c *telegramClient) get(ctx context.Context, method string) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/%s", c.apiBase, method), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, redact.Err(err, c.token)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	var tgResp struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &tgResp); err != nil || !tgResp.OK {
		return nil, fmt.Errorf("getMe not ok")
	}
	return tgResp.Result, nil
}

func (c *telegramClient) call(ctx context.Context, method string, params map[string]string) error {
	start := time.Now()
	defer func() { apiLatency.WithLabelValues(method).Observe(time.Since(start).Seconds()) }()

	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}

	req, err := http.NewRequestWithContext(ctx, "POST",
		fmt.Sprintf("%s/%s", c.apiBase, method),
		bytes.NewBufferString(form.Encode()),
	)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return redact.Err(fmt.Errorf("http: %w", err), c.token)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))

	var tgResp struct {
		OK          bool   `json:"ok"`
		ErrorCode   int    `json:"error_code"`
		Description string `json:"description"`
		Parameters  *struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(body, &tgResp); err != nil {
		return fmt.Errorf("unmarshal: %w", err)
	}
	if !tgResp.OK {
		tgErr := &telegramError{Code: tgResp.ErrorCode, Description: tgResp.Description}
		if tgResp.Parameters != nil {
			tgErr.RetryAfter = tgResp.Parameters.RetryAfter
		}
		return tgErr
	}
	return nil
}

// callResult behaves like call but returns the parsed "result" field —
// used where the caller needs data back (e.g. the sent message's id for
// auto-delete scheduling), not just success/failure.
func (c *telegramClient) callResult(ctx context.Context, method string, params map[string]string) (json.RawMessage, error) {
	start := time.Now()
	defer func() { apiLatency.WithLabelValues(method).Observe(time.Since(start).Seconds()) }()

	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}

	req, err := http.NewRequestWithContext(ctx, "POST",
		fmt.Sprintf("%s/%s", c.apiBase, method),
		bytes.NewBufferString(form.Encode()),
	)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, redact.Err(fmt.Errorf("http: %w", err), c.token)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))

	var tgResp struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  *struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(body, &tgResp); err != nil {
		return nil, fmt.Errorf("unmarshal: %w", err)
	}
	if !tgResp.OK {
		tgErr := &telegramError{Code: tgResp.ErrorCode, Description: tgResp.Description}
		if tgResp.Parameters != nil {
			tgErr.RetryAfter = tgResp.Parameters.RetryAfter
		}
		return nil, tgErr
	}
	return tgResp.Result, nil
}

func (c *telegramClient) deleteMessage(ctx context.Context, chatID, msgID int64) error {
	return c.call(ctx, "deleteMessage", map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.FormatInt(msgID, 10),
	})
}

// purgeMessagesMaxPerCall is the Bot API's own hard limit for one
// deleteMessages call.
const purgeMessagesMaxPerCall = 100

// purgeMessages bulk-deletes messageIDs via deleteMessages, chunked to
// purgeMessagesMaxPerCall per call — command-handler already caps the
// total range it ever sends (plan 008 §8.1's "سقف batch رعایت شود"), this
// chunking is what actually makes an over-cap or multi-chunk future caller
// safe against the Bot API's own limit.
func (c *telegramClient) purgeMessages(ctx context.Context, chatID int64, messageIDs []int64) error {
	for i := 0; i < len(messageIDs); i += purgeMessagesMaxPerCall {
		end := min(i+purgeMessagesMaxPerCall, len(messageIDs))
		idsJSON, err := json.Marshal(messageIDs[i:end])
		if err != nil {
			return fmt.Errorf("marshal purge chunk: %w", err)
		}
		if err := c.call(ctx, "deleteMessages", map[string]string{
			"chat_id":     strconv.FormatInt(chatID, 10),
			"message_ids": string(idsJSON),
		}); err != nil {
			return err
		}
	}
	return nil
}

// banUser bans a member, natively temporary when untilDate > 0 (plan 018
// §Phase A — "ban دائمی فقط" → "banChatMember با until_date"). Telegram
// itself auto-unbans at that time; no scheduler task is created or needed
// for the expiry, matching this project's native-first principle (a
// capability Telegram already enforces should never be simulated with a
// bot-side timer). revokeMessages is per-policy (plan 018's own "به‌جای
// هاردکد" — previously always "true"), read by the caller from
// groupsettings.Settings.BanRevokeMessages.
func (c *telegramClient) banUser(ctx context.Context, chatID, userID, untilDate int64, revokeMessages bool) error {
	params := map[string]string{
		"chat_id":         strconv.FormatInt(chatID, 10),
		"user_id":         strconv.FormatInt(userID, 10),
		"revoke_messages": strconv.FormatBool(revokeMessages),
	}
	if untilDate > 0 {
		params["until_date"] = strconv.FormatInt(untilDate, 10)
	}
	return c.call(ctx, "banChatMember", params)
}

func (c *telegramClient) unbanUser(ctx context.Context, chatID, userID int64) error {
	return c.call(ctx, "unbanChatMember", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"user_id": strconv.FormatInt(userID, 10),
	})
}

// kickUser removes userID from chatID without a lasting ban entry: ban
// (which removes them immediately, always permanent + always revoking
// messages — a kick's ban is a removal mechanism, not a moderation
// decision with its own duration/message-retention policy) followed by
// unban with only_if_banned=true (Telegram's own documented pattern for
// "remove but allow rejoining" — plain unbanChatMember would also try to
// remove a still-present member as a side effect, which only_if_banned
// suppresses for anyone who wasn't already banned).
func (c *telegramClient) kickUser(ctx context.Context, chatID, userID int64) error {
	if err := c.banUser(ctx, chatID, userID, 0, true); err != nil {
		return err
	}
	return c.call(ctx, "unbanChatMember", map[string]string{
		"chat_id":        strconv.FormatInt(chatID, 10),
		"user_id":        strconv.FormatInt(userID, 10),
		"only_if_banned": "true",
	})
}

// promoteUser grants (promote=true) or strips (promote=false) a fixed,
// deliberately conservative admin-rights bundle — delete/restrict/pin/
// invite, never can_promote_members or can_change_info — via Telegram's
// own single promoteChatMember call (there is no separate "demote" method;
// demoting is calling this with every flag false). Per-flag granular
// promotion (letting an admin choose exactly which rights to grant) is a
// follow-up, not built here.
//
// can_change_info/can_promote_members are sent EXPLICITLY as "false" on
// every call, not simply omitted — found live (2026-09-06): this project's
// self-hosted Bot API server (lukaszraczylo/tdlib-telegram-bot-api-docker)
// treats an OMITTED boolean field on promoteChatMember as "leave this
// specific right exactly as it already is," not Telegram's own documented
// "unset means false." A field this call never mentioned could carry
// forward can_change_info=true indefinitely from a single, one-off manual
// promotion (a human toggling it on once via Telegram's own app UI) —
// every SUBSEQUENT promoteUser call (routine re-promotions, reconcile-
// triggered re-adds, ...) silently preserved that stale value forever
// instead of correcting it, even though this function's own doc comment
// already claimed these two rights were "never granted." Sending false
// outright, every time, makes that claim actually true regardless of
// whatever the account's rights happened to be a moment before this call.
func (c *telegramClient) promoteUser(ctx context.Context, chatID, userID int64, promote bool) error {
	v := "false"
	if promote {
		v = "true"
	}
	return c.call(ctx, "promoteChatMember", map[string]string{
		"chat_id":                strconv.FormatInt(chatID, 10),
		"user_id":                strconv.FormatInt(userID, 10),
		"can_delete_messages":    v,
		"can_restrict_members":   v,
		"can_invite_users":       v,
		"can_pin_messages":       v,
		"can_manage_video_chats": v,
		"can_change_info":        "false",
		"can_promote_members":    "false",
	})
}

// approveJoinRequest / declineJoinRequest resolve a pending chat_join_request
// (plan 008 §9.3) — the bot must be an administrator with the "invite users"
// right for either call to succeed; that's an admin-configuration
// precondition, not something this client checks.
func (c *telegramClient) approveJoinRequest(ctx context.Context, chatID, userID int64) error {
	return c.call(ctx, "approveChatJoinRequest", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"user_id": strconv.FormatInt(userID, 10),
	})
}

func (c *telegramClient) declineJoinRequest(ctx context.Context, chatID, userID int64) error {
	return c.call(ctx, "declineChatJoinRequest", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"user_id": strconv.FormatInt(userID, 10),
	})
}

// telegramChatAdmin is one entry from getChatAdministrators — the fields
// plan 037's reconciliation sweep needs (mirrors
// command-handler/telegram.go's own getChatAdministrators, which additionally
// builds a display name for /setup; this one doesn't need that), plus
// (plan 074) Status and the real per-capability rights fields, so the
// sweep can derive an accurate permission bitmask instead of a hardcoded
// default — the exact same fields dispatcher now parses from the live
// chat_member event stream (services/dispatcher/dispatcher/dispatcher.go's
// rawChatMember), kept in sync by hand since these are two independent
// Go modules with no shared client type.
type telegramChatAdmin struct {
	UserID             int64
	IsBot              bool
	Status             string // "creator" or "administrator" — getChatAdministrators never returns any other status
	CanDeleteMessages  bool
	CanRestrictMembers bool
	CanPromoteMembers  bool
	CanChangeInfo      bool
	CanPinMessages     bool
	CanManageChat      bool
}

// getChatAdministrators returns every admin in a group (including the
// creator) — used by plan 037's admin reconciliation sweep to detect drift
// against group_admins.
func (c *telegramClient) getChatAdministrators(ctx context.Context, chatID int64) ([]telegramChatAdmin, error) {
	result, err := c.callResult(ctx, "getChatAdministrators", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
	})
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Status string `json:"status"`
		User   struct {
			ID    int64 `json:"id"`
			IsBot bool  `json:"is_bot"`
		} `json:"user"`
		CanDeleteMessages  bool `json:"can_delete_messages"`
		CanRestrictMembers bool `json:"can_restrict_members"`
		CanPromoteMembers  bool `json:"can_promote_members"`
		CanChangeInfo      bool `json:"can_change_info"`
		CanPinMessages     bool `json:"can_pin_messages"`
		CanManageChat      bool `json:"can_manage_chat"`
	}
	if err := json.Unmarshal(result, &raw); err != nil {
		return nil, fmt.Errorf("unmarshal getChatAdministrators: %w", err)
	}
	admins := make([]telegramChatAdmin, len(raw))
	for i, a := range raw {
		admins[i] = telegramChatAdmin{
			UserID: a.User.ID, IsBot: a.User.IsBot, Status: a.Status,
			CanDeleteMessages:  a.CanDeleteMessages,
			CanRestrictMembers: a.CanRestrictMembers,
			CanPromoteMembers:  a.CanPromoteMembers,
			CanChangeInfo:      a.CanChangeInfo,
			CanPinMessages:     a.CanPinMessages,
			CanManageChat:      a.CanManageChat,
		}
	}
	return admins, nil
}

// ── Plan 017 Phase F: Forum/Topics ──────────────────────────────────────────
// Every method below verified against GramIO (createForumTopicResult
// additionally against aiogram) before being built — see
// plans/038-forum-topics-api-coverage.md. Grep-confirmed before writing that
// plan: message_thread_id/ForumTopic/is_forum appear nowhere else in this
// codebase — dispatcher doesn't even parse message_thread_id yet.

// createForumTopicResult creates a new forum topic, returning its
// message_thread_id. iconColor/iconCustomEmojiID are sent only when
// set (0/empty omitted).
func (c *telegramClient) createForumTopicResult(ctx context.Context, chatID int64, name string, iconColor int, iconCustomEmojiID string) (int64, error) {
	params := map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"name":    name,
	}
	if iconColor != 0 {
		params["icon_color"] = strconv.Itoa(iconColor)
	}
	if iconCustomEmojiID != "" {
		params["icon_custom_emoji_id"] = iconCustomEmojiID
	}
	result, err := c.callResult(ctx, "createForumTopic", params)
	if err != nil {
		return 0, err
	}
	var topic struct {
		MessageThreadID int64 `json:"message_thread_id"`
	}
	if err := json.Unmarshal(result, &topic); err != nil {
		c.log.Warn("unmarshal message_thread_id failed", logger.Error(err))
	}
	return topic.MessageThreadID, nil
}

// editForumTopic renames a topic and/or changes its icon. Unlike most
// optional string fields in this file, an empty name is NOT omitted here —
// Telegram documents empty/unset name as "keep the current name," a real
// meaningful value for this specific field, not "send nothing."
func (c *telegramClient) editForumTopic(ctx context.Context, chatID, messageThreadID int64, name, iconCustomEmojiID string) error {
	params := map[string]string{
		"chat_id":           strconv.FormatInt(chatID, 10),
		"message_thread_id": strconv.FormatInt(messageThreadID, 10),
		"name":              name,
	}
	if iconCustomEmojiID != "" {
		params["icon_custom_emoji_id"] = iconCustomEmojiID
	}
	return c.call(ctx, "editForumTopic", params)
}

func (c *telegramClient) closeForumTopic(ctx context.Context, chatID, messageThreadID int64) error {
	return c.call(ctx, "closeForumTopic", map[string]string{
		"chat_id":           strconv.FormatInt(chatID, 10),
		"message_thread_id": strconv.FormatInt(messageThreadID, 10),
	})
}

func (c *telegramClient) reopenForumTopic(ctx context.Context, chatID, messageThreadID int64) error {
	return c.call(ctx, "reopenForumTopic", map[string]string{
		"chat_id":           strconv.FormatInt(chatID, 10),
		"message_thread_id": strconv.FormatInt(messageThreadID, 10),
	})
}

func (c *telegramClient) deleteForumTopic(ctx context.Context, chatID, messageThreadID int64) error {
	return c.call(ctx, "deleteForumTopic", map[string]string{
		"chat_id":           strconv.FormatInt(chatID, 10),
		"message_thread_id": strconv.FormatInt(messageThreadID, 10),
	})
}

func (c *telegramClient) unpinAllForumTopicMessages(ctx context.Context, chatID, messageThreadID int64) error {
	return c.call(ctx, "unpinAllForumTopicMessages", map[string]string{
		"chat_id":           strconv.FormatInt(chatID, 10),
		"message_thread_id": strconv.FormatInt(messageThreadID, 10),
	})
}

func (c *telegramClient) editGeneralForumTopic(ctx context.Context, chatID int64, name string) error {
	return c.call(ctx, "editGeneralForumTopic", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"name":    name,
	})
}

func (c *telegramClient) closeGeneralForumTopic(ctx context.Context, chatID int64) error {
	return c.call(ctx, "closeGeneralForumTopic", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
	})
}

func (c *telegramClient) reopenGeneralForumTopic(ctx context.Context, chatID int64) error {
	return c.call(ctx, "reopenGeneralForumTopic", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
	})
}

func (c *telegramClient) hideGeneralForumTopic(ctx context.Context, chatID int64) error {
	return c.call(ctx, "hideGeneralForumTopic", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
	})
}

func (c *telegramClient) unhideGeneralForumTopic(ctx context.Context, chatID int64) error {
	return c.call(ctx, "unhideGeneralForumTopic", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
	})
}

func (c *telegramClient) unpinAllGeneralForumTopicMessages(ctx context.Context, chatID int64) error {
	return c.call(ctx, "unpinAllGeneralForumTopicMessages", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
	})
}

func (c *telegramClient) unpinAllMessages(ctx context.Context, chatID int64) error {
	return c.call(ctx, "unpinAllChatMessages", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
	})
}

func (c *telegramClient) pinMessage(ctx context.Context, chatID, msgID int64, silent bool) error {
	return c.call(ctx, "pinChatMessage", map[string]string{
		"chat_id":              strconv.FormatInt(chatID, 10),
		"message_id":           strconv.FormatInt(msgID, 10),
		"disable_notification": strconv.FormatBool(silent),
	})
}

// unpinMessage unpins one specific message (/unpin on a reply), unlike
// unpinAllMessages above (/unpin with no reply — Rose's own convention for
// the no-target case, kept for backward compatibility with any existing
// no-reply callers).
func (c *telegramClient) unpinMessage(ctx context.Context, chatID, msgID int64) error {
	return c.call(ctx, "unpinChatMessage", map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.FormatInt(msgID, 10),
	})
}

// restrictUser mutes/unmutes via restrictChatMember (plan 018 §Phase 0 — a
// live moderation hole, fixed here, not deferred behind the rest of that
// plan's larger redesign). The previous payload sent only
// can_send_messages/can_send_media_messages/can_send_polls/
// can_send_other_messages — can_send_media_messages was removed in Bot API
// 6.5 (Feb 2023), split into six separate flags. Telegram silently ignores
// an unrecognized field rather than erroring, so a "muted" user could still
// send photos, videos, voice notes, audio, and documents — only text/polls/
// stickers-and-other were actually blocked.
//
// Fixed by sending all 16 current ChatPermissions flags explicitly, traced
// against Telegram's own Bot API changelog
// (https://core.telegram.org/bots/api-changelog) entry by entry: the 8
// original fields, minus can_send_media_messages (removed 6.5) plus its 6
// replacements (6.5) plus can_manage_topics (6.3) plus can_edit_tag (9.5)
// plus can_react_to_messages (10.0) = 16. Plus use_independent_chat_permissions
// (also added 6.5) so this permissions object is interpreted standalone.
// Phase 0 deliberately keeps the existing all-or-nothing mute/unmute
// semantics (every flag toggles together on canSend) — unmute restoring the
// group's own default permission profile instead of "everything true" is
// plan 018 Phase A's job, not this fix's.
//
// restore, when non-nil, replaces the uniform all-true/all-false payload
// with its exact flags. Two callers use this: unmuting a user with the
// group's own captured default ChatPermissions (groupsettings.ChatStatus.
// Permissions, refreshed by chatstatussweep.go) instead of granting every
// permission Telegram has (found 2026-08-15); and a deliberately partial
// mute — e.g. forced-add's ActionRequest.AllowInviteWhileMuted — that keeps
// exactly one flag on while muting everything else. nil keeps the pre-fix
// uniform behavior.
func (c *telegramClient) restrictUser(ctx context.Context, chatID, userID, untilDate int64, unmute bool, restore *groupsettings.ChatPermissionsSnapshot) error {
	params := map[string]string{
		"chat_id":                          strconv.FormatInt(chatID, 10),
		"user_id":                          strconv.FormatInt(userID, 10),
		"permissions":                      chatPermissionsJSON(unmute, restore),
		"use_independent_chat_permissions": "true",
	}
	if untilDate > 0 {
		params["until_date"] = strconv.FormatInt(untilDate, 10)
	}
	return c.call(ctx, "restrictChatMember", params)
}

// chatPermissionsJSON builds the ChatPermissions JSON object restrictUser/
// setChatPermissions send: profile's exact flags when one is supplied
// (whether restoring a group's own captured defaults on unmute, or a
// deliberately partial mute like forced-add's invite-still-allowed one),
// otherwise the uniform all-flags-same-value fallback (allChatPermissionsJSON).
func chatPermissionsJSON(allow bool, profile *groupsettings.ChatPermissionsSnapshot) string {
	if profile != nil {
		if b, err := json.Marshal(profile); err == nil {
			return string(b)
		}
	}
	return allChatPermissionsJSON(allow)
}

// allChatPermissionsJSON builds the 16-flag ChatPermissions JSON object
// (plan 018 §Phase 0's own trace against Telegram's Bot API changelog),
// every flag set to the same allow value — the shared payload both
// restrictUser (per-user mute/unmute) and setChatPermissions (whole-group
// lock/unlock, below) send. setChatPermissions had the exact same
// can_send_media_messages bug restrictUser did until this fix (plan 017
// Phase C): only 2 of 16 flags were ever set, so "locking" a group only
// blocked plain text — photos, videos, polls, and everything else the
// missing 14 flags cover still went through.
func allChatPermissionsJSON(allow bool) string {
	canSend := "false"
	if allow {
		canSend = "true"
	}
	return fmt.Sprintf(
		`{"can_send_messages":%s,"can_send_audios":%s,"can_send_documents":%s,"can_send_photos":%s,"can_send_videos":%s,"can_send_video_notes":%s,"can_send_voice_notes":%s,"can_send_polls":%s,"can_send_other_messages":%s,"can_add_web_page_previews":%s,"can_change_info":%s,"can_invite_users":%s,"can_pin_messages":%s,"can_manage_topics":%s,"can_edit_tag":%s,"can_react_to_messages":%s}`,
		canSend, canSend, canSend, canSend, canSend, canSend, canSend, canSend, canSend,
		canSend, canSend, canSend, canSend, canSend, canSend, canSend,
	)
}

// SendOptions carries the optional Bot API send parameters plan 018 §Phase B
// adds client capability for: link-preview control, silent delivery, and
// reply threading via the modern reply_parameters object (Bot API 7.0+;
// sendMessageWithMarkup below still uses the legacy flat
// reply_to_message_id field for its own existing callers — this is new
// capability alongside it, not a replacement of it). Coordinated with Plan
// 013's future renderer: this is only the client's *capability* to send
// these fields, not a policy decision about which messages should use
// them — that's Plan 013's UX job. No existing send method's behavior
// changes; a caller opts in by calling sendMessageWithOptions directly.
type SendOptions struct {
	// DisableLinkPreview suppresses Telegram's automatic link preview for
	// any URL in the message text.
	DisableLinkPreview bool
	// DisableNotification sends the message silently (no push notification
	// sound on recipients' devices).
	DisableNotification bool
	// ReplyToMessageID, when nonzero, threads the send as a reply via the
	// modern reply_parameters object.
	ReplyToMessageID int64
	// ReceiverUserID and CallbackQueryID (plan 018 §Phase D, Bot API 10.2)
	// make the send an ephemeral message in a group/supergroup: visible
	// only to ReceiverUserID, never shown to the rest of the chat, so it
	// needs no auto-delete task — the whole point of this capability.
	// CallbackQueryID is optional context (which callback triggered this
	// send, if any); ReceiverUserID alone is what makes the send
	// ephemeral, so an ephemeral message can be sent proactively, with no
	// button press involved — which is what the automated moderation
	// notices in models.appendAutoNotice do.
	//
	// Correction (2026-08-21, re-verified against the PaulSonOfLars/
	// telegram-bot-api-spec mirror at Bot API 10.2): the earlier note here
	// claimed "no dedicated edit/delete-ephemeral methods were found."
	// They do exist — deleteEphemeralMessage, editEphemeralMessageText/
	// Media/Caption/ReplyMarkup, each addressed by (chat_id,
	// receiver_user_id, ephemeral_message_id). None are implemented here
	// because nothing needs them yet: the only ephemeral producer is a
	// fire-and-forget notice that is never edited and never deleted.
	// Adding them unused would repeat this codebase's most common defect —
	// a capability built with no caller, which then rots untested until
	// someone wires it up and discovers it never worked (exactly what
	// happened to this very field; see unmarshalSentIDs).
	ReceiverUserID  int64
	CallbackQueryID string
	// ReplyMarkup, when set, is a raw JSON-encoded Telegram inline
	// keyboard passed through to reply_markup untouched — same contract
	// as ActionRequest.ReplyMarkup.
	ReplyMarkup string
}

func (o SendOptions) applyTo(params map[string]string) {
	if o.DisableLinkPreview {
		params["link_preview_options"] = `{"is_disabled":true}`
	}
	if o.DisableNotification {
		params["disable_notification"] = "true"
	}
	if o.ReplyToMessageID != 0 {
		params["reply_parameters"] = fmt.Sprintf(`{"message_id":%d}`, o.ReplyToMessageID)
	}
	if o.ReceiverUserID != 0 {
		params["receiver_user_id"] = strconv.FormatInt(o.ReceiverUserID, 10)
	}
	if o.CallbackQueryID != "" {
		params["callback_query_id"] = o.CallbackQueryID
	}
	if o.ReplyMarkup != "" {
		params["reply_markup"] = o.ReplyMarkup
	}
}

// sendMessageWithOptions is sendMessage plus SendOptions — see that type's
// own doc comment. Returns the sent message's ID, same as
// sendMessageResult, so a caller can schedule auto-delete/track it.
func (c *telegramClient) sendMessageWithOptions(ctx context.Context, chatID int64, text string, opts SendOptions) (int64, error) {
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"text":       text,
		"parse_mode": "HTML",
	}
	opts.applyTo(params)
	result, err := c.callResult(ctx, "sendMessage", params)
	if err != nil {
		return 0, err
	}
	msgID, ephemeralID := c.unmarshalSentIDs(result)
	if opts.ReceiverUserID != 0 {
		// Ephemeral send: message_id is always 0 here, and the ephemeral
		// id is this message's only handle. Returned so the caller can
		// tell success from failure — NOT so it can be fed to
		// deleteMessage/editMessageText, which address a different id
		// space (see unmarshalSentIDs).
		return ephemeralID, nil
	}
	return msgID, nil
}

func (c *telegramClient) sendMessage(ctx context.Context, chatID int64, text string) error {
	return c.call(ctx, "sendMessage", map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"text":       text,
		"parse_mode": "HTML",
	})
}

// sendMessageResult sends a message and returns its message_id, so the
// caller can schedule an auto-delete of this specific message later.
func (c *telegramClient) sendMessageResult(ctx context.Context, chatID int64, text string) (int64, error) {
	result, err := c.callResult(ctx, "sendMessage", map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"text":       text,
		"parse_mode": "HTML",
	})
	if err != nil {
		return 0, err
	}
	return c.unmarshalMessageID(result), nil
}

// sendRichMessageResult calls the self-hosted Bot API server's
// sendRichMessage method with a raw HTML body. No current caller: found
// broken live 2026-09-06 (see models.ActionSendRichMessage's own doc
// comment for the full story — the server accepts the call, but the
// message it delivers has no content when read back over real MTProto)
// and reverted at its only call site. Kept, not deleted, only in case a
// future investigation finds a wire-format fix; do not wire this up to
// new user-facing content without first re-verifying real delivery.
func (c *telegramClient) sendRichMessageResult(ctx context.Context, chatID int64, htmlContent, replyMarkup string) (int64, error) {
	richMessage, err := json.Marshal(map[string]string{"html": htmlContent})
	if err != nil {
		return 0, fmt.Errorf("marshal rich_message: %w", err)
	}
	params := map[string]string{
		"chat_id":      strconv.FormatInt(chatID, 10),
		"rich_message": string(richMessage),
	}
	if replyMarkup != "" {
		params["reply_markup"] = replyMarkup
	}
	result, err := c.callResult(ctx, "sendRichMessage", params)
	if err != nil {
		return 0, err
	}
	return c.unmarshalMessageID(result), nil
}

// sendMessageWithMarkupResult is sendMessageWithMarkup plus the sent
// message's ID — used by scheduled posts (plan 008 §11.1), which need
// both an inline keyboard and a message reference for auto-delete
// scheduling, unlike sendMessageWithMarkup's existing callers (/panel),
// which never auto-delete.
func (c *telegramClient) sendMessageWithMarkupResult(ctx context.Context, chatID int64, text, replyMarkup string) (int64, error) {
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"text":       text,
		"parse_mode": "HTML",
	}
	if replyMarkup != "" {
		params["reply_markup"] = replyMarkup
	}
	result, err := c.callResult(ctx, "sendMessage", params)
	if err != nil {
		return 0, err
	}
	return c.unmarshalMessageID(result), nil
}

// sendPhotoResult mirrors sendMessageWithMarkupResult for a photo post.
func (c *telegramClient) sendPhotoResult(ctx context.Context, chatID int64, fileID, caption, replyMarkup string, replyToMessageID int64) (int64, error) {
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"photo":      fileID,
		"caption":    caption,
		"parse_mode": "HTML",
	}
	if replyMarkup != "" {
		params["reply_markup"] = replyMarkup
	}
	if replyToMessageID != 0 {
		params["reply_parameters"] = fmt.Sprintf(`{"message_id":%d}`, replyToMessageID)
	}
	result, err := c.callResult(ctx, "sendPhoto", params)
	if err != nil {
		return 0, err
	}
	return c.unmarshalMessageID(result), nil
}

// editMessageText replaces an existing message's text and inline keyboard —
// used by /panel's section navigation to avoid a delete+resend flicker.
// Telegram only permits this when called by the same bot that sent the
// message, which the caller (action-worker's execute()) already ensured by
// pinning this ActionRequest to that exact bot via BotID.
func (c *telegramClient) editMessageText(ctx context.Context, chatID, msgID int64, text, replyMarkup string) error {
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.FormatInt(msgID, 10),
		"text":       text,
		"parse_mode": "HTML",
	}
	if replyMarkup != "" {
		params["reply_markup"] = replyMarkup
	}
	return c.call(ctx, "editMessageText", params)
}

// answerCallbackQuery dismisses a callback query's loading spinner and
// optionally shows a short toast. Best-effort: Telegram requires this be
// called by the same bot that received the callback query, which this
// system doesn't track — see command-handler/panel.go for the trade-off.
func (c *telegramClient) answerCallbackQuery(ctx context.Context, callbackQueryID, text string) error {
	params := map[string]string{"callback_query_id": callbackQueryID}
	if text != "" {
		params["text"] = text
	}
	return c.call(ctx, "answerCallbackQuery", params)
}

// restore is the group's own captured default ChatPermissions — see
// restrictUser's own doc comment for the full rationale; the same
// all-true-by-default bug applied here to reopening a locked group.
func (c *telegramClient) setChatPermissions(ctx context.Context, chatID int64, open bool, restore *groupsettings.ChatPermissionsSnapshot) error {
	return c.call(ctx, "setChatPermissions", map[string]string{
		"chat_id":                          strconv.FormatInt(chatID, 10),
		"permissions":                      chatPermissionsJSON(open, restore),
		"use_independent_chat_permissions": "true",
	})
}

// ── Plan 017 Phase C: moderation toolbox coverage ───────────────────────────
// Every method below verified field-by-field against real, independently-
// published API references (multiple third-party library docs cross-
// checked, since core.telegram.org is DNS-filtered on this sandbox host
// and a single vendored-spec fetch already once gave an unreliable "not
// found" result for a method that does exist — see CHANGELOG for the
// verification trail) rather than assumed.

// banChatSenderChat/unbanChatSenderChat ban/unban a channel identity from
// posting in this chat "as" that channel (Telegram's "send as channel"
// feature) — the sender_chat spam vector prog.md flags as otherwise
// unblockable: a spammer posting via a channel identity isn't a "user" any
// existing ban/mute/kick call can target.
func (c *telegramClient) banChatSenderChat(ctx context.Context, chatID, senderChatID int64) error {
	return c.call(ctx, "banChatSenderChat", map[string]string{
		"chat_id":        strconv.FormatInt(chatID, 10),
		"sender_chat_id": strconv.FormatInt(senderChatID, 10),
	})
}

func (c *telegramClient) unbanChatSenderChat(ctx context.Context, chatID, senderChatID int64) error {
	return c.call(ctx, "unbanChatSenderChat", map[string]string{
		"chat_id":        strconv.FormatInt(chatID, 10),
		"sender_chat_id": strconv.FormatInt(senderChatID, 10),
	})
}

// deleteMessageReaction removes one message's reaction from a specific
// user or chat (sender_chat) — userID/actorChatID are mutually exclusive
// per Telegram's own contract; pass 0 for whichever doesn't apply. The bot
// needs can_delete_messages.
func (c *telegramClient) deleteMessageReaction(ctx context.Context, chatID, messageID, userID, actorChatID int64) error {
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.FormatInt(messageID, 10),
	}
	if userID != 0 {
		params["user_id"] = strconv.FormatInt(userID, 10)
	}
	if actorChatID != 0 {
		params["actor_chat_id"] = strconv.FormatInt(actorChatID, 10)
	}
	return c.call(ctx, "deleteMessageReaction", params)
}

// deleteAllMessageReactions removes up to 10000 recent reactions in a
// chat added by a given user or sender chat (same mutually-exclusive
// userID/actorChatID contract as deleteMessageReaction) — reaction-flood
// cleanup with one call instead of one per reaction.
func (c *telegramClient) deleteAllMessageReactions(ctx context.Context, chatID, userID, actorChatID int64) error {
	params := map[string]string{"chat_id": strconv.FormatInt(chatID, 10)}
	if userID != 0 {
		params["user_id"] = strconv.FormatInt(userID, 10)
	}
	if actorChatID != 0 {
		params["actor_chat_id"] = strconv.FormatInt(actorChatID, 10)
	}
	return c.call(ctx, "deleteAllMessageReactions", params)
}

// setMessageReaction sets (or, with an empty emoji, clears) the bot's own
// reaction on a message — a lightweight acknowledgment (e.g. reacting to a
// /report instead of sending a reply message), not a moderation action.
func (c *telegramClient) setMessageReaction(ctx context.Context, chatID, messageID int64, emoji string) error {
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.FormatInt(messageID, 10),
	}
	if emoji != "" {
		reaction, _ := json.Marshal([]map[string]string{{"type": "emoji", "emoji": emoji}})
		params["reaction"] = string(reaction)
	}
	// Omitting "reaction" entirely clears the bot's own reaction — Telegram's documented behavior for an absent/empty array.
	return c.call(ctx, "setMessageReaction", params)
}

// setChatAdministratorCustomTitle sets a promoted admin's custom title
// label (0-16 chars, no emoji — Telegram's own limit, not re-validated
// here; an out-of-range value is Telegram's own 400 to classify like any
// other API error).
func (c *telegramClient) setChatAdministratorCustomTitle(ctx context.Context, chatID, userID int64, customTitle string) error {
	return c.call(ctx, "setChatAdministratorCustomTitle", map[string]string{
		"chat_id":      strconv.FormatInt(chatID, 10),
		"user_id":      strconv.FormatInt(userID, 10),
		"custom_title": customTitle,
	})
}

// setChatMemberTag sets (or, with an empty tag, clears) a regular
// member's tag label — needs the bot's own can_manage_tags admin right,
// distinct from setChatAdministratorCustomTitle (which only applies to
// promoted admins).
func (c *telegramClient) setChatMemberTag(ctx context.Context, chatID, userID int64, tag string) error {
	return c.call(ctx, "setChatMemberTag", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"user_id": strconv.FormatInt(userID, 10),
		"tag":     tag,
	})
}

// ── Plan 017 Phase E, sub-step 2: message-edit & chat-profile coverage ──────
// Every method below verified against at least two independently-published
// API references (GramIO + aiogram method docs) before being built — see
// plans/033-message-edit-chat-profile-api-coverage.md for the trail.
// setChatPhoto is deliberately not included: its photo parameter is
// InputFile-only (no file_id reuse), and this client has no multipart-
// upload transport, only the form-url-encoded call/callResult below.

// editMessageCaption replaces an existing message's caption (and,
// optionally, its inline keyboard) — for messages sent with media, where
// editMessageText doesn't apply.
func (c *telegramClient) editMessageCaption(ctx context.Context, chatID, msgID int64, caption, replyMarkup string) error {
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.FormatInt(msgID, 10),
		"caption":    caption,
		"parse_mode": "HTML",
	}
	if replyMarkup != "" {
		params["reply_markup"] = replyMarkup
	}
	return c.call(ctx, "editMessageCaption", params)
}

// editMessageReplyMarkup replaces only a message's inline keyboard, leaving
// its text/caption untouched. Unlike editMessageCaption/editMessageText's
// reply_markup, an empty replyMarkup here is meaningful (Telegram's
// documented way to remove an existing keyboard), so it is always sent,
// never omitted.
func (c *telegramClient) editMessageReplyMarkup(ctx context.Context, chatID, msgID int64, replyMarkup string) error {
	return c.call(ctx, "editMessageReplyMarkup", map[string]string{
		"chat_id":      strconv.FormatInt(chatID, 10),
		"message_id":   strconv.FormatInt(msgID, 10),
		"reply_markup": replyMarkup,
	})
}

// editMessageMedia replaces a message's media (photo/video/animation/audio/
// document) by file_id, optionally with a new caption/keyboard. mediaType
// must be one of Telegram's InputMedia type strings ("photo", "video", ...).
func (c *telegramClient) editMessageMedia(ctx context.Context, chatID, msgID int64, mediaType, fileID, caption, replyMarkup string) error {
	media, _ := json.Marshal(map[string]string{
		"type":       mediaType,
		"media":      fileID,
		"caption":    caption,
		"parse_mode": "HTML",
	})
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.FormatInt(msgID, 10),
		"media":      string(media),
	}
	if replyMarkup != "" {
		params["reply_markup"] = replyMarkup
	}
	return c.call(ctx, "editMessageMedia", params)
}

// setChatTitle sets a group/supergroup/channel's title (1-128 chars per
// Telegram's own limit, not re-validated here).
func (c *telegramClient) setChatTitle(ctx context.Context, chatID int64, title string) error {
	return c.call(ctx, "setChatTitle", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"title":   title,
	})
}

// setChatDescription sets (or, with an empty description, clears) a chat's
// description — description is always sent, including empty, matching
// Telegram's documented clear-by-omission-or-empty behavior.
func (c *telegramClient) setChatDescription(ctx context.Context, chatID int64, description string) error {
	return c.call(ctx, "setChatDescription", map[string]string{
		"chat_id":     strconv.FormatInt(chatID, 10),
		"description": description,
	})
}

// setChatStickerSet assigns a supergroup's group sticker set by name — the
// bot needs can_set_sticker_set, and the group needs a sticker set slot
// available (a Telegram boost-level requirement, not checked here).
func (c *telegramClient) setChatStickerSet(ctx context.Context, chatID int64, stickerSetName string) error {
	return c.call(ctx, "setChatStickerSet", map[string]string{
		"chat_id":          strconv.FormatInt(chatID, 10),
		"sticker_set_name": stickerSetName,
	})
}

// deleteChatStickerSet removes a supergroup's group sticker set.
func (c *telegramClient) deleteChatStickerSet(ctx context.Context, chatID int64) error {
	return c.call(ctx, "deleteChatStickerSet", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
	})
}

// sendChatAction broadcasts a transient "bot is doing X" status (e.g.
// "typing") for up to 5 seconds. action must be one of Telegram's
// documented enum values (typing, upload_photo, record_video,
// upload_video, record_voice, upload_voice, upload_document,
// choose_sticker, find_location, record_video_note, upload_video_note);
// callers are internal Go code supplying a constant, not external input,
// so no client-side allowlist is enforced here.
func (c *telegramClient) sendChatAction(ctx context.Context, chatID int64, action string) error {
	return c.call(ctx, "sendChatAction", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"action":  action,
	})
}

// copyMessage copies a message into another chat without Telegram's
// "Forwarded from" attribution (unlike forwardMessage), returning the new
// message's id so callers can track/auto-delete it — mirrors
// sendMessageResult's existing return-id precedent. Useful for log-channel
// mirroring and notes (Plan 017 Phase E's stated use case for this method).
func (c *telegramClient) copyMessage(ctx context.Context, toChatID, fromChatID, msgID int64) (int64, error) {
	result, err := c.callResult(ctx, "copyMessage", map[string]string{
		"chat_id":      strconv.FormatInt(toChatID, 10),
		"from_chat_id": strconv.FormatInt(fromChatID, 10),
		"message_id":   strconv.FormatInt(msgID, 10),
	})
	if err != nil {
		return 0, err
	}
	return c.unmarshalMessageID(result), nil
}

// ── Plan 017 Phase E, sub-step 3: media-send toolbox ─────────────────────────
// Every method below verified against GramIO's per-method reference pages
// (sendPoll/sendDice additionally cross-checked against aiogram) before
// being built — see plans/035-media-send-toolbox-api-coverage.md. Each
// returns the new message's id (mirroring sendPhotoResult's existing
// precedent, built for scheduled-post auto-delete tracking), since Phase
// E's own stated use case for this cluster is media-rich welcome/rules/
// goodbye messages (plan 008 §11.1's scheduled posts).

// sendDocumentUpload uploads content fresh as a new document — unlike
// sendDocumentResult below (and every other send*Result method in this
// file), this one has no pre-existing Telegram file_id to reuse, so it
// needs an actual multipart/form-data body instead of call/callResult's
// form-url-encoded one. First (and, as of this writing, only) caller:
// /backup's fallback when the JSON export is too long for one text
// message (models.ActionSendDocument's own doc comment has the size-
// ceiling rationale). Kept deliberately minimal — one file field, no
// InputFile thumbnail/multi-attach support — rather than building a
// general-purpose upload framework nothing else needs yet.
func (c *telegramClient) sendDocumentUpload(ctx context.Context, chatID int64, filename string, content []byte, caption string) (int64, error) {
	start := time.Now()
	defer func() { apiLatency.WithLabelValues("sendDocument_upload").Observe(time.Since(start).Seconds()) }()

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("chat_id", strconv.FormatInt(chatID, 10))
	if caption != "" {
		_ = mw.WriteField("caption", caption)
		_ = mw.WriteField("parse_mode", "HTML")
	}
	part, err := mw.CreateFormFile("document", filename)
	if err != nil {
		return 0, fmt.Errorf("create form file: %w", err)
	}
	if _, err := part.Write(content); err != nil {
		return 0, fmt.Errorf("write document content: %w", err)
	}
	if err := mw.Close(); err != nil {
		return 0, fmt.Errorf("close multipart writer: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST",
		fmt.Sprintf("%s/sendDocument", c.apiBase), &body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, redact.Err(fmt.Errorf("http: %w", err), c.token)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))

	var tgResp struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  *struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(respBody, &tgResp); err != nil {
		return 0, fmt.Errorf("unmarshal: %w", err)
	}
	if !tgResp.OK {
		tgErr := &telegramError{Code: tgResp.ErrorCode, Description: tgResp.Description}
		if tgResp.Parameters != nil {
			tgErr.RetryAfter = tgResp.Parameters.RetryAfter
		}
		return 0, tgErr
	}
	return c.unmarshalMessageID(tgResp.Result), nil
}

func (c *telegramClient) sendDocumentResult(ctx context.Context, chatID int64, fileID, caption, replyMarkup string) (int64, error) {
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"document":   fileID,
		"caption":    caption,
		"parse_mode": "HTML",
	}
	if replyMarkup != "" {
		params["reply_markup"] = replyMarkup
	}
	result, err := c.callResult(ctx, "sendDocument", params)
	if err != nil {
		return 0, err
	}
	return c.unmarshalMessageID(result), nil
}

func (c *telegramClient) sendVideoResult(ctx context.Context, chatID int64, fileID, caption, replyMarkup string) (int64, error) {
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"video":      fileID,
		"caption":    caption,
		"parse_mode": "HTML",
	}
	if replyMarkup != "" {
		params["reply_markup"] = replyMarkup
	}
	result, err := c.callResult(ctx, "sendVideo", params)
	if err != nil {
		return 0, err
	}
	return c.unmarshalMessageID(result), nil
}

func (c *telegramClient) sendAnimationResult(ctx context.Context, chatID int64, fileID, caption, replyMarkup string) (int64, error) {
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"animation":  fileID,
		"caption":    caption,
		"parse_mode": "HTML",
	}
	if replyMarkup != "" {
		params["reply_markup"] = replyMarkup
	}
	result, err := c.callResult(ctx, "sendAnimation", params)
	if err != nil {
		return 0, err
	}
	return c.unmarshalMessageID(result), nil
}

func (c *telegramClient) sendVoiceResult(ctx context.Context, chatID int64, fileID, caption, replyMarkup string) (int64, error) {
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"voice":      fileID,
		"caption":    caption,
		"parse_mode": "HTML",
	}
	if replyMarkup != "" {
		params["reply_markup"] = replyMarkup
	}
	result, err := c.callResult(ctx, "sendVoice", params)
	if err != nil {
		return 0, err
	}
	return c.unmarshalMessageID(result), nil
}

// sendStickerResult has no caption parameter — verified: unlike every
// other media send method here, sendSticker doesn't accept one.
func (c *telegramClient) sendStickerResult(ctx context.Context, chatID int64, fileID, replyMarkup string) (int64, error) {
	params := map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"sticker": fileID,
	}
	if replyMarkup != "" {
		params["reply_markup"] = replyMarkup
	}
	result, err := c.callResult(ctx, "sendSticker", params)
	if err != nil {
		return 0, err
	}
	return c.unmarshalMessageID(result), nil
}

// sendDiceResult sends an animated dice/dart/basketball/etc. emoji whose
// final value is chosen server-side. emoji, when empty, is omitted —
// Telegram's own documented default (🎲) applies, not hardcoded here; no
// client-side validation against the 6-emoji enum (internal callers supply
// a constant, same trust boundary as sendChatAction's action parameter).
func (c *telegramClient) sendDiceResult(ctx context.Context, chatID int64, emoji string) (int64, error) {
	params := map[string]string{"chat_id": strconv.FormatInt(chatID, 10)}
	if emoji != "" {
		params["emoji"] = emoji
	}
	result, err := c.callResult(ctx, "sendDice", params)
	if err != nil {
		return 0, err
	}
	return c.unmarshalMessageID(result), nil
}

// sendPollResult sends a regular (non-quiz) poll. options is marshaled as
// Bot API 7.0+'s InputPollOption object array ({"text": "..."}), not the
// deprecated bare-string-array form. Quiz mode (type "quiz",
// correct_option_ids, explanation) is a distinct parameter shape,
// deliberately not built this pass — see plan 035's scope boundaries.
func (c *telegramClient) sendPollResult(ctx context.Context, chatID int64, question string, options []string, anonymous, allowsMultipleAnswers bool) (int64, error) {
	opts := make([]map[string]string, len(options))
	for i, o := range options {
		opts[i] = map[string]string{"text": o}
	}
	optsJSON, _ := json.Marshal(opts)
	result, err := c.callResult(ctx, "sendPoll", map[string]string{
		"chat_id":                 strconv.FormatInt(chatID, 10),
		"question":                question,
		"options":                 string(optsJSON),
		"is_anonymous":            strconv.FormatBool(anonymous),
		"allows_multiple_answers": strconv.FormatBool(allowsMultipleAnswers),
	})
	if err != nil {
		return 0, err
	}
	return c.unmarshalMessageID(result), nil
}

// stopPoll closes an existing poll. No reply_markup parameter is exposed —
// no current caller needs to also swap the keyboard on close.
func (c *telegramClient) stopPoll(ctx context.Context, chatID, msgID int64) error {
	return c.call(ctx, "stopPoll", map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.FormatInt(msgID, 10),
	})
}

// mediaGroupItem is one entry of sendMediaGroupResult's InputMedia[] array —
// mediaType is one of Telegram's InputMedia type strings ("photo", "video",
// "document", "audio").
type mediaGroupItem struct {
	MediaType string
	FileID    string
	Caption   string
}

// sendMediaGroupResult sends 2-10 media items as a single album, returning
// each sent message's id in the same order as items.
func (c *telegramClient) sendMediaGroupResult(ctx context.Context, chatID int64, items []mediaGroupItem) ([]int64, error) {
	media := make([]map[string]string, len(items))
	for i, it := range items {
		media[i] = map[string]string{
			"type":       it.MediaType,
			"media":      it.FileID,
			"caption":    it.Caption,
			"parse_mode": "HTML",
		}
	}
	mediaJSON, err := json.Marshal(media)
	if err != nil {
		return nil, fmt.Errorf("marshal media group: %w", err)
	}
	result, err := c.callResult(ctx, "sendMediaGroup", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"media":   string(mediaJSON),
	})
	if err != nil {
		return nil, err
	}
	var sent []struct {
		MessageID int64 `json:"message_id"`
	}
	if err := json.Unmarshal(result, &sent); err != nil {
		c.log.Warn("unmarshal sendMediaGroup result failed", logger.Error(err))
	}
	ids := make([]int64, len(sent))
	for i, s := range sent {
		ids[i] = s.MessageID
	}
	return ids, nil
}

// forwardMessageResult forwards a message into another chat, keeping
// Telegram's "Forwarded from" attribution — unlike copyMessage, the actual
// distinction between the two per Phase E's own description.
func (c *telegramClient) forwardMessageResult(ctx context.Context, toChatID, fromChatID, msgID int64) (int64, error) {
	result, err := c.callResult(ctx, "forwardMessage", map[string]string{
		"chat_id":      strconv.FormatInt(toChatID, 10),
		"from_chat_id": strconv.FormatInt(fromChatID, 10),
		"message_id":   strconv.FormatInt(msgID, 10),
	})
	if err != nil {
		return 0, err
	}
	return c.unmarshalMessageID(result), nil
}

// ── Plan 017 Phase B, sub-step 2: ChatFullInfo group-status fields ─────────
// (plan 050). getChat's response body is ChatFullInfo, a large object; only
// the 5 fields this codebase actually stores are parsed below — field names
// and types verified against two independent sources before writing this,
// GramIO (https://gramio.dev/telegram/types/chatfullinfo) and aiogram
// (https://docs.aiogram.dev/en/latest/api/types/chat_full_info.html), both
// agreeing exactly: join_by_request (bool, optional), has_visible_history
// (bool, optional), slow_mode_delay (int, optional), has_aggressive_anti_
// spam_enabled (bool, optional — administrators only), unrestrict_boost_
// count (int, optional). Grep-confirmed before writing this that none of
// these five names, nor ChatFullInfo/getChat itself, appeared anywhere in
// this codebase (re-confirming plan 037's own "genuinely missing" finding
// rather than trusting it secondhand) — see plans/050-chatfullinfo-group-status.md.

// chatFullInfoStatus is the group-status subset of ChatFullInfo this
// codebase stores — not a full mirror of every ChatFullInfo field (photo,
// bio, business hours, birthdate, etc. have no consumer and are
// deliberately omitted), same "only what's actually read" discipline as
// telegramChatAdmin above.
type chatFullInfoStatus struct {
	JoinByRequest                bool
	HasVisibleHistory            bool
	SlowModeDelay                int
	HasAggressiveAntiSpamEnabled bool
	UnrestrictBoostCount         int
	// Permissions is the group's own default ChatPermissions, when Telegram
	// includes one (omitted entirely for a chat with no admin-configured
	// restrictions) — see groupsettings.ChatPermissionsSnapshot's own doc
	// comment for why this is captured.
	Permissions *groupsettings.ChatPermissionsSnapshot
}

// getChatFullInfo calls getChat and extracts the group-status subset of its
// ChatFullInfo response. Every field parsed here is optional per Telegram's
// own spec — several ("has_visible_history", "has_aggressive_anti_spam_
// enabled") are documented as visible only to chat administrators, and all
// five apply only to supergroups. Telegram simply omits an inapplicable
// field from the JSON rather than sending a null, which unmarshals cleanly
// into these fields' Go zero values (false/0) — not an error, and not
// distinguishable here from "really false/0"; plan 050's consumer
// (chatstatussweep.go) documents that as an accepted, non-actionable
// ambiguity rather than a gap to solve.
func (c *telegramClient) getChatFullInfo(ctx context.Context, chatID int64) (chatFullInfoStatus, error) {
	result, err := c.callResult(ctx, "getChat", map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
	})
	if err != nil {
		return chatFullInfoStatus{}, err
	}
	var raw struct {
		JoinByRequest                bool                                   `json:"join_by_request"`
		HasVisibleHistory            bool                                   `json:"has_visible_history"`
		SlowModeDelay                int                                    `json:"slow_mode_delay"`
		HasAggressiveAntiSpamEnabled bool                                   `json:"has_aggressive_anti_spam_enabled"`
		UnrestrictBoostCount         int                                    `json:"unrestrict_boost_count"`
		Permissions                  *groupsettings.ChatPermissionsSnapshot `json:"permissions"`
	}
	if err := json.Unmarshal(result, &raw); err != nil {
		return chatFullInfoStatus{}, fmt.Errorf("unmarshal getChat: %w", err)
	}
	return chatFullInfoStatus{
		JoinByRequest:                raw.JoinByRequest,
		HasVisibleHistory:            raw.HasVisibleHistory,
		SlowModeDelay:                raw.SlowModeDelay,
		HasAggressiveAntiSpamEnabled: raw.HasAggressiveAntiSpamEnabled,
		UnrestrictBoostCount:         raw.UnrestrictBoostCount,
		Permissions:                  raw.Permissions,
	}, nil
}

// ── Plan 011 §4.3: bot visibility facts (plan 051) ─────────────────────────
// visibility_mode must never be guessed (plan 011 §4.3's own explicit
// rule) — the Bot Registry needs getMe's can_read_all_group_messages as one
// of the two facts it's built from. botID() above already calls getMe once
// per bot at startup and caches the result; can_read_all_group_messages is
// parsed from that exact same response (see the CanReadAllGroupMessages
// field added to botID()'s own decode struct) rather than this adding a
// second API round trip just to read one more field off a call already
// being made. Field name/semantics verified against two independent
// sources before writing this: GramIO (https://gramio.dev/telegram/methods/
// getme) and aiogram's User type docs (https://docs.aiogram.dev/en/v3.21.0/
// api/types/user.html), both agreeing exactly — can_read_all_group_messages
// is a bool, present only in getMe's own response, true when this bot's
// Group Privacy mode is disabled in BotFather. Grep-confirmed before writing
// this that neither can_read_all_group_messages nor CanReadAllGroupMessages
// appeared anywhere in this codebase yet — see plans/051-bot-visibility-facts.md.
//
// This is capture only: no caller in this file or elsewhere persists the
// value into shared/botregistry's new visibility-facts storage yet (see
// plan 051's own scope boundary) — action-worker's telegramClient has no
// group context of its own to pair this bot-level fact with a per-group
// admin snapshot, and building that live pipeline is explicitly out of
// scope for this foundation sub-step, matching plan 049's precedent.

// canReadAllGroupMessages returns getMe's can_read_all_group_messages for
// this bot and whether that fact has actually been captured yet (false,
// false before the first successful botID() call — never confused with a
// real "false" value). Ensures botID() has run at least once, since that is
// still this client's sole getMe call site.
func (c *telegramClient) canReadAllGroupMessages() (value bool, known bool) {
	c.botID()
	return c.cachedCanReadAllGroupMessages, c.cachedCanReadAllGroupMessagesKnown
}
