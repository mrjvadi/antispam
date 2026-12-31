package userbotpool

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"golang.org/x/time/rate"
)

// opPolicy is one op's complete rule (2026-08-30, explicit user follow-up:
// the first version of this file was just a map[string]bool allowlist —
// "این policies که نوشتی خیلی خوب نیست، خیلی قوی بنویس" (these policies
// aren't very good, write them much stronger)). A userbot account is a
// real Telegram identity with real-world consequences (bans, FLOOD_WAIT,
// spam reports) for misuse, so "allowed" alone isn't enough — every op
// here also gets:
//
//   - validate: strict payload-shape/value checking, run BEFORE the op's
//     own handler ever touches the MTProto client. Malformed, oversized,
//     or out-of-policy input (e.g. a private-chat target on send_message)
//     is rejected here, not discovered as a confusing error three calls
//     deep.
//   - limiter: an explicit rate cap, fleet-account-wide (shared/
//     userbotagent's relay carries no caller identity to key a per-caller
//     limiter on — one real account has one real flood budget, regardless
//     of who's asking). Motivated by a real incident the same day: a bug
//     that let SendCode fire in a tight restart loop got this account's
//     phone number silently throttled by Telegram's own anti-abuse
//     system. This is that same protection, applied deliberately instead
//     of learned the hard way.
//
// An op with no entry here is rejected outright — dispatchAgentOp never
// reaches validate/limiter for it, let alone the MTProto client.
type opPolicy struct {
	validate func(payload json.RawMessage) error
	limiter  *rate.Limiter
}

// maxSendMessageTextRunes matches Telegram's own sendMessage text limit —
// rejecting an oversized payload here is one JSON unmarshal, not a wasted
// MTProto round trip that fails anyway.
const maxSendMessageTextRunes = 4096

var agentPolicies = map[string]*opPolicy{
	"ping": {
		validate: validateNone,
		limiter:  rate.NewLimiter(rate.Every(time.Second), 5),
	},
	"join_invite": {
		validate: validateJoinInvite,
		// Real Telegram joins are the single most flood-sensitive MTProto
		// call this account makes (see client.go's own withFloodWait doc
		// comment on the incident that motivated it) — capped hard.
		limiter: rate.NewLimiter(rate.Every(30*time.Second), 2),
	},
	"join_username": {
		validate: validateJoinUsername,
		// Same real-Telegram-join flood sensitivity as join_invite, same
		// cap.
		limiter: rate.NewLimiter(rate.Every(30*time.Second), 2),
	},
	"send_message": {
		validate: validateSendMessage,
		limiter:  rate.NewLimiter(rate.Every(2*time.Second), 5),
	},
	"ping_reply": {
		validate: validatePingReply,
		// Two real sends per call (ack + measured result) — same cap as
		// send_message itself would give either one alone.
		limiter: rate.NewLimiter(rate.Every(2*time.Second), 5),
	},
	"read_recent": {
		validate: validateReadRecent,
		limiter:  rate.NewLimiter(rate.Every(time.Second), 10),
	},
	"click_button": {
		validate: validateClickButton,
		// A real button press is a deliberate, one-at-a-time human action
		// — this cap matches that, not a rapid-fire automation pace.
		limiter: rate.NewLimiter(rate.Every(2*time.Second), 5),
	},
	"purge_user": {
		validate: validatePurgeUser,
		// A messages.search + up-to-maxDeleteMessagesPerRequest deletes in
		// one op — same class of real-account cost as delete_messages
		// itself, same cap.
		limiter: rate.NewLimiter(rate.Every(10*time.Second), 3),
	},
	"delete_messages": {
		validate: validateDeleteMessages,
		// A bulk delete is already the "fell through the Bot API's own
		// cap" fallback path (cmdhandler/purge.go) — real admins trigger
		// this rarely and never rapid-fire, so a tight cap here catches
		// abuse without ever being felt in normal use.
		limiter: rate.NewLimiter(rate.Every(10*time.Second), 3),
	},
	"message_authors": {
		validate: validateDeleteMessages,
		// Read-only author resolution (same payload shape as
		// delete_messages), gated by identity + chat allowlist in
		// agentgate.go; capped like read_recent.
		limiter: rate.NewLimiter(rate.Every(time.Second), 10),
	},
	"leave_chat": {
		validate: validateLeaveChat,
		// As tightly capped as join_invite — leaving and rejoining
		// repeatedly is exactly the kind of pattern Telegram's own
		// anti-abuse systems watch for on a real account.
		limiter: rate.NewLimiter(rate.Every(30*time.Second), 2),
	},
}

// maxDeleteMessagesPerRequest bounds one delete_messages call's id count
// — generous for any real /purge (which is itself capped well below this
// before delegating here, see cmdhandler/purge.go's own cap), but not
// unbounded: a caller asking to delete thousands of messages in one shot
// is a bug or abuse, not a real moderation action.
const maxDeleteMessagesPerRequest = 2000

// validatePurgeUser mirrors validateDeleteMessages' shape — limit is
// capped at the same maxDeleteMessagesPerRequest a bare id-list delete
// already enforces, since purge_user's own search step can return at
// most that many ids before DeleteMessages ever sees them.
func validatePurgeUser(payload json.RawMessage) error {
	var p struct {
		ChatID int64 `json:"chat_id"`
		UserID int64 `json:"user_id"`
		Limit  int   `json:"limit"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf(`invalid payload: need {"chat_id": ..., "user_id": ..., "limit": ...}`)
	}
	if p.ChatID >= 0 {
		return fmt.Errorf("chat_id must be a group/channel id (negative)")
	}
	if p.UserID <= 0 {
		return fmt.Errorf("user_id is required")
	}
	if p.Limit <= 0 {
		return fmt.Errorf("limit must be positive")
	}
	if p.Limit > maxDeleteMessagesPerRequest {
		return fmt.Errorf("limit %d exceeds the %d-per-request cap", p.Limit, maxDeleteMessagesPerRequest)
	}
	return nil
}

func validateDeleteMessages(payload json.RawMessage) error {
	var p struct {
		ChatID     int64 `json:"chat_id"`
		MessageIDs []int `json:"message_ids"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf(`invalid payload: need {"chat_id": ..., "message_ids": [...]}`)
	}
	if p.ChatID >= 0 {
		return fmt.Errorf("chat_id must be a group/channel id (negative)")
	}
	if len(p.MessageIDs) == 0 {
		return fmt.Errorf("message_ids must not be empty")
	}
	if len(p.MessageIDs) > maxDeleteMessagesPerRequest {
		return fmt.Errorf("message_ids has %d entries, exceeds the %d-per-request cap", len(p.MessageIDs), maxDeleteMessagesPerRequest)
	}
	for _, id := range p.MessageIDs {
		if id <= 0 {
			return fmt.Errorf("message id %d is not a valid (positive) message id", id)
		}
	}
	return nil
}

// agentOpPolicy returns op's policy and whether it exists at all — a
// missing entry means "not allowed", full stop, before validate or the
// rate limiter are ever consulted.
func agentOpPolicy(op string) (*opPolicy, bool) {
	p, ok := agentPolicies[op]
	return p, ok
}

func validateNone(json.RawMessage) error { return nil }

func validateJoinInvite(payload json.RawMessage) error {
	var p struct {
		Invite string `json:"invite"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf(`invalid payload: need {"invite": "..."}`)
	}
	invite := strings.TrimSpace(p.Invite)
	if invite == "" {
		return fmt.Errorf("invite must not be empty")
	}
	if len(invite) > 200 {
		return fmt.Errorf("invite is implausibly long (%d chars)", len(invite))
	}
	// A real invite is always a t.me link, a tg:// deep link, or a bare
	// hash (see client.go's inviteHash) — anything else can't possibly be
	// one, so reject it here instead of spending an MTProto round trip
	// (one of the two hardest-capped calls this account makes) finding
	// out.
	if !strings.Contains(invite, "t.me/") && !strings.HasPrefix(invite, "tg://") && !isPlausibleInviteHash(invite) {
		return fmt.Errorf("does not look like a t.me invite link or hash")
	}
	return nil
}

// validateJoinUsername mirrors validateJoinInvite's own shape — a bare
// username (with or without a leading "@") has a much simpler valid
// character set than an invite hash, per Telegram's own username rules
// (5-32 chars, letters/digits/underscore, must start with a letter) — but
// this only rejects what could never possibly be valid, not every rule
// Telegram itself enforces server-side.
func validateJoinUsername(payload json.RawMessage) error {
	var p struct {
		Username string `json:"username"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf(`invalid payload: need {"username": "..."}`)
	}
	username := strings.TrimPrefix(strings.TrimSpace(p.Username), "@")
	if username == "" {
		return fmt.Errorf("username must not be empty")
	}
	if len(username) > 32 {
		return fmt.Errorf("username is implausibly long (%d chars)", len(username))
	}
	for _, r := range username {
		isAllowed := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
		if !isAllowed {
			return fmt.Errorf("username contains a character Telegram usernames never do: %q", r)
		}
	}
	return nil
}

func isPlausibleInviteHash(s string) bool {
	if len(s) < 10 {
		return false
	}
	for _, r := range s {
		isAllowed := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-'
		if !isAllowed {
			return false
		}
	}
	return true
}

func validateSendMessage(payload json.RawMessage) error {
	var p struct {
		ChatID int64  `json:"chat_id"`
		Text   string `json:"text"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf(`invalid payload: need {"chat_id": ..., "text": "..."}`)
	}
	if p.ChatID == 0 {
		return fmt.Errorf("chat_id is required")
	}
	// Restricted to groups/channels (negative Bot-API-style IDs) on
	// purpose: this relay has no caller-identity or destination allowlist
	// of its own, so letting it DM an arbitrary positive user ID would
	// turn one policy bug into a spam vector against real people, not
	// just against groups this account already chose to join.
	if p.ChatID > 0 {
		return fmt.Errorf("chat_id must be a group/channel id (negative) — private-chat sends are not on this policy's allowlist")
	}
	if strings.TrimSpace(p.Text) == "" {
		return fmt.Errorf("text must not be empty")
	}
	if len([]rune(p.Text)) > maxSendMessageTextRunes {
		return fmt.Errorf("text exceeds Telegram's %d-rune message limit", maxSendMessageTextRunes)
	}
	return nil
}

func validateClickButton(payload json.RawMessage) error {
	var p struct {
		ChatID    int64  `json:"chat_id"`
		MessageID int    `json:"message_id"`
		Data      string `json:"data"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf(`invalid payload: need {"chat_id": ..., "message_id": ..., "data": "..."}`)
	}
	if p.ChatID >= 0 {
		return fmt.Errorf("chat_id must be a group/channel id (negative)")
	}
	if p.MessageID <= 0 {
		return fmt.Errorf("message_id is required")
	}
	if p.Data == "" {
		return fmt.Errorf("data (the button's callback_data) must not be empty")
	}
	// Telegram's own callback_data limit (see shared/telegramfmt's
	// MaxCallbackDataBytes) — no valid button can exceed it.
	if len(p.Data) > 64 {
		return fmt.Errorf("data exceeds Telegram's 64-byte callback_data limit")
	}
	return nil
}

func validatePingReply(payload json.RawMessage) error {
	var p struct {
		ChatID int64 `json:"chat_id"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf(`invalid payload: need {"chat_id": ...}`)
	}
	if p.ChatID >= 0 {
		return fmt.Errorf("chat_id must be a group/channel id (negative)")
	}
	return nil
}

func validateLeaveChat(payload json.RawMessage) error {
	var p struct {
		ChatID int64 `json:"chat_id"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf(`invalid payload: need {"chat_id": ...}`)
	}
	if p.ChatID >= 0 {
		return fmt.Errorf("chat_id must be a group/channel id (negative)")
	}
	return nil
}

func validateReadRecent(payload json.RawMessage) error {
	var p struct {
		ChatID int64 `json:"chat_id"`
		Limit  int   `json:"limit"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf(`invalid payload: need {"chat_id": ...}`)
	}
	if p.ChatID == 0 {
		return fmt.Errorf("chat_id is required")
	}
	if p.Limit < 0 || p.Limit > 100 {
		return fmt.Errorf("limit must be between 0 and 100")
	}
	return nil
}
