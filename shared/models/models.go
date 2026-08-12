package models

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// EventEnvelope is the compatibility-ready metadata contract for new events.
// Existing unwrapped events remain decodable during migration; new producers
// should embed this envelope so replay, tracing and causation are explicit.
type EventEnvelope struct {
	EventID       string    `json:"event_id"`
	SchemaVersion int       `json:"schema_version"`
	Producer      string    `json:"producer"`
	CorrelationID string    `json:"correlation_id,omitempty"`
	CausationID   string    `json:"causation_id,omitempty"`
	TraceID       string    `json:"trace_id,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	ReceivedAt    time.Time `json:"received_at,omitempty"`
	TelegramID    int64     `json:"telegram_update_id,omitempty"`
	BotID         int64     `json:"bot_id,omitempty"`
}

func NewEventEnvelope(producer string, telegramID, botID int64) EventEnvelope {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return EventEnvelope{EventID: fmt.Sprintf("%s-%d", producer, time.Now().UnixNano()), SchemaVersion: 1, Producer: producer, CreatedAt: time.Now(), TelegramID: telegramID, BotID: botID}
	}
	return EventEnvelope{EventID: hex.EncodeToString(raw[:]), SchemaVersion: 1, Producer: producer, CreatedAt: time.Now(), TelegramID: telegramID, BotID: botID}
}

// ── Incoming events (Dispatcher → Workers) ────────────────────────────────────

type RawUpdate struct {
	UpdateID int64  `json:"update_id"`
	Payload  []byte `json:"payload"` // raw Telegram JSON
}

type ChannelPostEvent struct {
	Envelope  EventEnvelope `json:"envelope"`
	UpdateID  int64         `json:"update_id"`
	MessageID int64         `json:"message_id"`
	ChatID    int64         `json:"chat_id"`
	Text      string        `json:"text,omitempty"`
	Caption   string        `json:"caption,omitempty"`
	Date      int64         `json:"date"`
}

// MessageObservedEvent (Plan 011 §6.1, Phase B) is a single, message-kind-
// independent "the bot saw this" signal — unlike SubjectText/SubjectMedia/
// SubjectCommand (each only covers its own routed kind, so no single
// existing subject equals "everything a group's members did"), this fires
// once per message regardless of how it later routes. Carries no Text —
// deliberately narrower than the master plan's own struct sketch: nothing
// consumes this event yet (Phase C's group-intelligence service is still
// unbuilt), so this first cut ships the metadata a future consumer needs to
// decide relevance without also shipping raw content nothing reads,
// matching Plan 011 Phase A's minimized-exposure decisions
// (plans/011-privacy-data-flow.md). Text/Entities can be added in the same
// additive way ChannelPostEvent/TextEvent already carry them, once Phase C
// exists to actually redact and consume them.
type MessageObservedEvent struct {
	Envelope        EventEnvelope `json:"envelope"`
	UpdateID        int64         `json:"update_id"`
	GroupID         int64         `json:"group_id"`
	MessageID       int64         `json:"message_id"`
	UserID          int64         `json:"user_id"`
	OccurredAt      time.Time     `json:"occurred_at"`
	ObservationKind string        `json:"observation_kind"` // created|edited
	MessageKind     string        `json:"message_kind"`     // text|photo|video|poll|...
	ReplyToMessage  bool          `json:"reply_to_message,omitempty"`
	IsCommand       bool          `json:"is_command,omitempty"`
	IsForwarded     bool          `json:"is_forwarded,omitempty"`
	IsInlineBot     bool          `json:"is_inline_bot,omitempty"`
	SenderIsBot     bool          `json:"sender_is_bot,omitempty"`
}

// ActionOutcomeEvent (Plan 011 §6.3, Phase B) reports what actually
// happened to an ActionRequest — a request publishing to action.queue.*
// says what should happen, not what did; a consumer that wants reliable
// activity (e.g. Plan 011's "confirmed_bot_deletions") must not infer
// success from the request alone. Carries no raw Reason, message text,
// bot token, or Telegram API URL — action-worker's own audit log already
// carries the Reason for admins; this event is metadata-only, matching
// §6.3's own explicit rule.
type ActionOutcomeEvent struct {
	Envelope EventEnvelope `json:"envelope"`
	// ActionID is the same idempotency key action-worker itself used to
	// dedup this request — a redelivered request that resolves to the
	// same outcome shares this id, so a consumer can dedup the same way.
	ActionID      string     `json:"action_id"`
	GroupID       int64      `json:"group_id"`
	Action        ActionType `json:"action"`
	Outcome       string     `json:"outcome"` // succeeded|already_applied|failed|uncertain
	Source        string     `json:"source"`  // rule|admin_command
	AffectedCount int        `json:"affected_count,omitempty"`
	TelegramClass string     `json:"telegram_class,omitempty"`
	// SentMessageID (plan 015 §8 item 4) is the Telegram message id a
	// send-type action (ActionSendMessage/ActionSendPhoto) produced —
	// zero/omitted for every other action type. This is the one genuinely
	// new piece of information action-worker's own TelegramMessageRef
	// carries that this event didn't already have; SenderBotID/ChatID
	// aren't duplicated here since GroupID/the audit log's
	// SelectedActionBot already cover that, per §6.3's own "no raw
	// content, minimal metadata" framing.
	SentMessageID int64     `json:"sent_message_id,omitempty"`
	OccurredAt    time.Time `json:"occurred_at"`
}

// MessageReactionEvent (Plan 011 §6.2) reports one user's (or, if
// Anonymous, one anonymous channel identity's) reaction change on a
// message. OldReaction/NewReaction carry only allowlisted reaction kinds —
// a standard emoji's own literal string, or the fixed labels
// "custom_emoji"/"paid" for the two non-emoji ReactionType variants
// (never a raw custom_emoji_id, an unbounded external identifier, unlike
// standard emoji's own inherently bounded set) — never an actor's user id,
// which this event doesn't need and never sends to AI (§6.2's own rule).
type MessageReactionEvent struct {
	Envelope    EventEnvelope `json:"envelope"`
	GroupID     int64         `json:"group_id"`
	MessageID   int64         `json:"message_id"`
	OldReaction []string      `json:"old_reaction,omitempty"`
	NewReaction []string      `json:"new_reaction,omitempty"`
	Anonymous   bool          `json:"anonymous,omitempty"`
	OccurredAt  time.Time     `json:"occurred_at"`
}

// ReactionCountItem is one MessageReactionCountEvent entry — Kind uses the
// same allowlisted-kind convention as MessageReactionEvent's own fields.
type ReactionCountItem struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// MessageReactionCountEvent (Plan 011 §6.2) reports the anonymous-reaction
// variant Telegram sends when individual reactors aren't disclosed — no
// actor identity exists to carry even if this event wanted to.
type MessageReactionCountEvent struct {
	Envelope   EventEnvelope       `json:"envelope"`
	GroupID    int64               `json:"group_id"`
	MessageID  int64               `json:"message_id"`
	Reactions  []ReactionCountItem `json:"reactions,omitempty"`
	OccurredAt time.Time           `json:"occurred_at"`
}

type ChatJoinRequestEvent struct {
	Envelope EventEnvelope `json:"envelope"`
	UpdateID int64         `json:"update_id"`
	ChatID   int64         `json:"chat_id"`
	UserID   int64         `json:"user_id"`
	Date     int64         `json:"date"`
}

type TextEvent struct {
	UpdateID    int64           `json:"update_id"`
	MessageID   int64           `json:"message_id"`
	ChatID      int64           `json:"chat_id"`
	UserID      int64           `json:"user_id"`
	Username    string          `json:"username"`
	Text        string          `json:"text"`
	Date        int64           `json:"date"`
	Entities    []MessageEntity `json:"entities,omitempty"`
	IsForwarded bool            `json:"is_forwarded,omitempty"`
	IsInlineBot bool            `json:"is_inline_bot,omitempty"` // sent via an inline bot (via_bot present)
	// BotLabel is which configured bot (e.g. "bot1", matching BOT_LABELS/
	// BOT_TOKEN_<LABEL>) this update arrived through — dispatcher already
	// knows this from the NATS subject it consumed
	// (telegram.updates.raw.<label>) for every update, but it's only
	// threaded onto the event when a consumer actually needs to reply
	// through the exact same bot rather than any candidate bot for the
	// group. The private-chat /panel flow is the first such consumer:
	// unlike a group, only the one bot a user is actually DMing can ever
	// message them — see command-handler/panelpv.go.
	BotLabel string `json:"bot_label,omitempty"`
}

type CommandEvent struct {
	TextEvent
	Command   string `json:"command"`   // e.g. "ban", "mute", "بن"
	TargetID  int64  `json:"target_id"` // resolved from reply or @mention
	ReplyToID int64  `json:"reply_to_id,omitempty"`
	Args      string `json:"args,omitempty"`
	// ReplyPhotoFileID/ReplyCaption carry the replied-to message's photo
	// and caption, when present — used by /setrules/setwelcome/setgoodbye
	// so an admin can reply to a photo to attach it to a MessageTemplate.
	// Empty for a non-reply or a reply to a non-photo message.
	ReplyPhotoFileID string `json:"reply_photo_file_id,omitempty"`
	ReplyCaption     string `json:"reply_caption,omitempty"`
	// ReplyText is the replied-to message's own plain text (distinct from
	// Caption, which only exists on a media message) — used by /restore to
	// read a /backup blob out of the message it's replying to.
	ReplyText string `json:"reply_text,omitempty"`
	// LanguageCode (Plan 013 §8.1, plan 044) is the sender's Telegram
	// client language (IETF BCP 47 tag), when Telegram reports it — raw
	// signal only; no normalization/fallback-chain resolution happens yet,
	// that's a separate future phase.
	LanguageCode string `json:"language_code,omitempty"`
}

// PanelCallbackEvent is one inline-keyboard button press on a /panel
// message — distinct from CommandEvent since it references an existing
// message (the panel) rather than being a freshly typed command, and needs
// CallbackQueryID to (best-effort) dismiss Telegram's loading spinner.
type PanelCallbackEvent struct {
	UpdateID        int64  `json:"update_id"`
	ChatID          int64  `json:"chat_id"`
	MessageID       int64  `json:"message_id"` // the panel message being acted on
	UserID          int64  `json:"user_id"`    // who clicked
	CallbackQueryID string `json:"callback_query_id"`
	Data            string `json:"data"` // callback_data, e.g. "pnl:fwd"
	Date            int64  `json:"date"`
	// BotID is the numeric id of the bot that sent the panel message —
	// read straight off callback_query.message.from.id, which Telegram
	// only ever populates with the message's own sender. Editing a
	// message (or answering the callback query that references it) only
	// works when done by this exact bot, so this is threaded through to
	// ActionRequest.BotID instead of going through normal candidate-bot
	// selection.
	BotID int64 `json:"bot_id,omitempty"`
	// LanguageCode — see CommandEvent's own field of the same name.
	LanguageCode string `json:"language_code,omitempty"`
}

// JoinGateCallbackEvent is one inline-button press on a join-gate prompt —
// captcha's "verify" tap or forced-join's "I joined" tap (phase 3H). Both
// gates share one event/subject/consumer since their shape is identical;
// Gate distinguishes which verification logic applies. Mirrors
// PanelCallbackEvent's BotID reasoning exactly (needed to answer the
// callback/edit the prompt from the exact bot that owns it).
type JoinGateCallbackEvent struct {
	ChatID          int64  `json:"chat_id"`
	MessageID       int64  `json:"message_id"`     // the join-gate prompt message
	UserID          int64  `json:"user_id"`        // who clicked
	TargetUserID    int64  `json:"target_user_id"` // who the prompt is actually for — must match UserID to count
	Gate            string `json:"gate"`           // "captcha" | "forced_join" | "join_request"
	CallbackQueryID string `json:"callback_query_id"`
	BotID           int64  `json:"bot_id,omitempty"`
	Date            int64  `json:"date"`
	// Choice is the opaque per-option token for a digits/math/multi_choice
	// captcha challenge's button press — empty for the plain "button" mode
	// (a tap is always correct) and for forced_join. The correct answer is
	// never derivable from Choice alone; the consumer looks it up
	// server-side (shared/redisstore GetCaptchaChoice).
	Choice string `json:"choice,omitempty"`
}

// Join-gate kinds (JoinGateCallbackEvent.Gate).
const (
	JoinGateCaptcha    = "captcha"
	JoinGateForcedJoin = "forced_join"
	// JoinGateJoinRequest is a captcha prompt DM'd to a user who sent a
	// chat_join_request (plan 008 §9.3) rather than posted in the group
	// itself — for this gate only, ChatID is parsed straight out of the
	// callback data (see dispatcher.routeCallbackQuery) since
	// cq.Message.Chat.ID in a private chat is the user's own id, not the
	// target group's.
	JoinGateJoinRequest = "join_request"
)

type MediaEvent struct {
	UpdateID    int64  `json:"update_id"`
	MessageID   int64  `json:"message_id"`
	ChatID      int64  `json:"chat_id"`
	UserID      int64  `json:"user_id"`
	FileID      string `json:"file_id"`
	MediaType   string `json:"media_type"` // photo, video, document, sticker, gif
	Date        int64  `json:"date"`
	IsForwarded bool   `json:"is_forwarded,omitempty"`
	IsInlineBot bool   `json:"is_inline_bot,omitempty"`
}

type ChatActionEvent struct {
	UpdateID int64  `json:"update_id"`
	ChatID   int64  `json:"chat_id"`
	UserID   int64  `json:"user_id"`
	Action   string `json:"action"` // join, leave, pin, bot_added
	Date     int64  `json:"date"`
	// AddedBy is who performed a "join" add (Telegram's new_chat_members
	// service message From field) — 0 when not applicable (any action other
	// than "join"), and equal to UserID for a self-join via invite link
	// (not a real "add", callers should not count that as one).
	AddedBy int64 `json:"added_by,omitempty"`
	// IsBot marks a "join" as a bot (not human) joining — set only on join,
	// so BlockUnknownBots/BlockBotAdder enforcement can tell the two apart.
	IsBot bool `json:"is_bot,omitempty"`
	// InviteLink is the invite link a "join" came through, when Telegram's
	// chat_member update carries one (prog.md §34) — empty when the join
	// wasn't via a link, or came in as a message.new_chat_members event
	// instead (that update type never carries invite-link data).
	InviteLink string `json:"invite_link,omitempty"`
	// InviteLinkCreatorID is who created InviteLink — 0 when InviteLink is
	// empty.
	InviteLinkCreatorID int64 `json:"invite_link_creator_id,omitempty"`
	// Username/FirstName are set on "join" (sybil-detection's similar-
	// profile-pattern check, prog.md §6.6, needs them and has no other
	// event carrying a joining user's profile data scoped to a specific
	// group — ProfileScanEvent has no ChatID) and on "leave" (Goodbye
	// template placeholders, plan 008 §8.5) — empty for every other action.
	Username  string `json:"username,omitempty"`
	FirstName string `json:"first_name,omitempty"`
	// The fields below are set only for Action == "promoted" (plan 074) —
	// Telegram's real per-capability admin rights for the promoted user,
	// carried through so events-manager can derive their actual
	// permission bitmask instead of a hardcoded Ban+Mute+Delete default.
	// IsCreator is true for an ownership-transfer-to-creator transition
	// (Telegram's "creator" status carries no individual can_* rights at
	// all — a creator implicitly has everything — so the 6 Can* fields
	// below are meaningless/zero-value whenever this is true).
	IsCreator          bool `json:"is_creator,omitempty"`
	CanDeleteMessages  bool `json:"can_delete_messages,omitempty"`
	CanRestrictMembers bool `json:"can_restrict_members,omitempty"`
	CanPromoteMembers  bool `json:"can_promote_members,omitempty"`
	CanChangeInfo      bool `json:"can_change_info,omitempty"`
	CanPinMessages     bool `json:"can_pin_messages,omitempty"`
	CanManageChat      bool `json:"can_manage_chat,omitempty"`
}

type ProfileScanEvent struct {
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Bio       string `json:"bio"`
}

type UtilityEvent struct {
	TextEvent
	Command string `json:"command"` // price, weather, ...
	Args    string `json:"args"`
}

// ── Cross-spam engine ─────────────────────────────────────────────────────────

type HashedEvent struct {
	UserID    int64  `json:"user_id"`
	GroupID   int64  `json:"group_id"`
	MessageID int64  `json:"message_id"`
	Hash      string `json:"hash"`
	Date      int64  `json:"date"`
	// SimHash is a similarity-preserving 64-bit hash of the normalized,
	// digit-masked text (prog.md §33) — stored for evidence/audit and for
	// an exact-match check today; genuine Hamming-distance-bounded
	// near-duplicate search is a follow-up, not implemented yet (a
	// mismatch here does not mean "definitely different").
	SimHash string `json:"sim_hash,omitempty"`
	// DomainSignature is every unique hostname found in the message,
	// sorted and joined — empty when the message has no links. Lets
	// cross-group matching catch "same domain, different wording" spam
	// campaigns that HashedEvent's text hash alone would miss.
	DomainSignature string `json:"domain_signature,omitempty"`
}

// ── Actions (Workers → action.queue.{group_id}) ───────────────────────────────

type ActionRequest struct {
	GroupID   int64      `json:"group_id"`
	UserID    int64      `json:"user_id"`
	MessageID int64      `json:"message_id"`
	Action    ActionType `json:"action"`
	Reason    string     `json:"reason"`
	Duration  int        `json:"duration_seconds,omitempty"`
	Global    bool       `json:"global,omitempty"`
	// IdempotencyKey, when set by the producer, identifies this specific
	// moderation decision (e.g. an aggregated result from multiple rules)
	// so a redelivered ActionRequest executes at most once. When empty,
	// action-worker derives a default key from GroupID/UserID/MessageID/
	// Action itself — producers don't need to set this today.
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	// Priority, when set by the producer, overrides the tier this request
	// is published under (see ActionSubject) — e.g. a welcome message
	// reuses ActionWarn but should never queue behind a ban. When empty,
	// the tier is derived from Action.
	Priority string `json:"priority,omitempty"`
	// RuleName/RuleVersion/Confidence carry audit explainability (prog.md
	// §23) from the producer that decided this action through to
	// action-worker's audit log — empty/nil when not applicable (e.g. a
	// direct admin command).
	RuleName    string   `json:"rule_name,omitempty"`
	RuleVersion string   `json:"rule_version,omitempty"`
	Confidence  *float64 `json:"confidence,omitempty"`
	// PhotoFileID, set only for ActionSendPhoto, is the Telegram file_id to
	// send — Reason doubles as the caption for that action.
	PhotoFileID string `json:"photo_file_id,omitempty"`
	// MessageIDs, set only for ActionPurge, is the full list of message
	// ids to bulk-delete — MessageID (singular) is unused for this action.
	MessageIDs []int64 `json:"message_ids,omitempty"`
	// ReplyMarkup, set only for ActionSendMessage/ActionSendPhoto, is a raw
	// JSON-encoded Telegram inline keyboard
	// (`{"inline_keyboard":[[...]]}`) — passed through to the Bot API's
	// reply_markup parameter untouched.
	ReplyMarkup string `json:"reply_markup,omitempty"`
	// ReplyToMessageID, set only for ActionSendMessage, threads the send as
	// a Telegram reply to that message (e.g. /report quoting the reported
	// message) instead of a plain top-level send.
	ReplyToMessageID int64 `json:"reply_to_message_id,omitempty"`
	// CallbackQueryID, set for ActionAnswerCallback, is the Telegram
	// callback_query id being answered — Reason doubles as the toast text.
	// Also usable on ActionSendMessage alongside Ephemeral/ReceiverUserID
	// (plan 018 §Phase D) as optional context for which callback triggered
	// an ephemeral send — the same field, not a duplicate, since both uses
	// mean exactly "the callback_query_id relevant to this action."
	CallbackQueryID string `json:"callback_query_id,omitempty"`
	// Ephemeral and ReceiverUserID (plan 018 §Phase D, Bot API 10.2), set
	// only for ActionSendMessage, make the send visible only to
	// ReceiverUserID in a group/supergroup — never shown to the rest of
	// the chat, so it needs no auto-delete task. This is only the
	// contract/client capacity for ephemeral sends; deciding *which*
	// messages should go ephemeral is Plan 013's UX job (see that plan's
	// own "دوباره‌سازی موازی ممنوع" instruction) — no producer sets
	// Ephemeral yet.
	Ephemeral      bool  `json:"ephemeral,omitempty"`
	ReceiverUserID int64 `json:"receiver_user_id,omitempty"`
	// BotID, when nonzero, pins execution to this exact bot instead of
	// going through the normal candidate-bot selection — required for
	// ActionEditMessage (and recommended for ActionAnswerCallback) since
	// Telegram only allows the bot that originally sent/received a
	// message/callback to edit it or answer it.
	BotID int64 `json:"bot_id,omitempty"`
	// SkipAggregation opts an ActionRequest out of the Action Aggregator
	// entirely. Originally added only for the action-worker's own failed-
	// aggregate-member retry (so a retry doesn't re-enter the same
	// aggregation window as its siblings), it's also the right escape
	// hatch for any ActionSendMessage that is its own independent
	// notification rather than one of several rules' opinions about the
	// same moderation decision — aggregationKeyFor has no MessageID to key
	// on for a plain send, so two unrelated sends to the same group within
	// the aggregation window would otherwise silently coalesce into one
	// (their Reason strings concatenated, one of the two texts effectively
	// lost) — see command-handler's forwardToLogChannel, found by live
	// testing when a log-channel-forward message merged with an unrelated
	// settings-confirm message sent moments earlier to the same group.
	SkipAggregation bool `json:"skip_aggregation,omitempty"`
}

// MinActionDurationSecs/MaxActionDurationSecs are Telegram's own
// documented restrictChatMember/banChatMember until_date rule (plan 018
// §Phase A's "native-first" time contract): an until_date less than 30
// seconds or more than 366 days from now is treated as permanent.
// ValidateDuration makes that explicit instead of relying on it silently
// — a Duration of, say, 15 seconds used to "work" only because it
// accidentally fell inside Telegram's own forever-window, not because it
// was ever validated as a real 15-second restriction.
const (
	MinActionDurationSecs = 30
	MaxActionDurationSecs = 366 * 24 * 3600
)

// ValidateDuration checks a Duration value meant for ActionMute/ActionBan.
// 0 is the explicit "permanent" sentinel and always valid. Any other value
// must fall in [MinActionDurationSecs, MaxActionDurationSecs] — outside
// that range, Telegram would either silently treat it as forever (an
// unintended permanent action from what looked like a temporary one) or
// reject the call outright, neither of which should happen silently here.
func ValidateDuration(seconds int) error {
	if seconds == 0 {
		return nil
	}
	if seconds < MinActionDurationSecs || seconds > MaxActionDurationSecs {
		return fmt.Errorf("duration %ds is outside the valid range — must be 0 (permanent) or between %ds and %ds", seconds, MinActionDurationSecs, MaxActionDurationSecs)
	}
	return nil
}

type ActionType string

const (
	ActionDelete ActionType = "delete"
	ActionMute   ActionType = "mute"
	ActionBan    ActionType = "ban"
	// ActionKick removes the user from the group without a lasting
	// blacklist entry — unlike ActionBan, they can rejoin via invite link.
	// See action-worker's telegramClient.kickUser.
	ActionKick        ActionType = "kick"
	ActionWarn        ActionType = "warn"
	ActionGlobalBan   ActionType = "global_ban"
	ActionLockGroup   ActionType = "lock_group"
	ActionUnlock      ActionType = "unlock_group" // unmute one user — see action-worker's execute()
	ActionUnban       ActionType = "unban"
	ActionReopenGroup ActionType = "reopen_group"
	// ActionPurge bulk-deletes ActionRequest.MessageIDs in one or more
	// chunked Bot API deleteMessages calls (100 ids/call max) — command-
	// handler computes which ids (reply-range or /purge N), action-worker
	// is still the only Telegram executor.
	ActionPurge ActionType = "purge"
	// ActionPin pins MessageID (the replied-to message — command-handler
	// rejects /pin with no reply before ever publishing this). ActionUnpin
	// unpins that same specific message when MessageID is set, or every
	// pinned message in the group when it's 0 (a bare /unpin with no
	// reply) — see action-worker's execute().
	ActionPin   ActionType = "pin"
	ActionUnpin ActionType = "unpin"
	// ActionPromote/ActionDemote grant/strip a fixed, deliberately
	// conservative admin-rights bundle (delete/restrict/pin/invite — never
	// can_promote_members or can_change_info by default). Per-flag
	// granular promotion is a follow-up, not built here — see
	// telegramClient.promoteUser.
	ActionPromote   ActionType = "promote"
	ActionDemote    ActionType = "demote"
	ActionSendPhoto ActionType = "send_photo" // Reason = caption, PhotoFileID = file_id
	// ActionSendMessage is a plain send — unlike ActionWarn it is never
	// auto-delete-scheduled, so it's safe for persistent content like a
	// /panel message. ReplyMarkup is optional.
	ActionSendMessage ActionType = "send_message"
	// ActionAnswerCallback dismisses a callback query's loading spinner.
	// Must be called by the same bot that received the callback query —
	// set ActionRequest.BotID (from PanelCallbackEvent.BotID) so
	// action-worker pins execution to that exact bot instead of picking
	// any candidate.
	ActionAnswerCallback ActionType = "answer_callback"
	// ActionEditMessage edits an existing message's text and inline
	// keyboard in place (Reason = new text, ReplyMarkup = new keyboard) —
	// used by /panel's section navigation instead of delete+resend, so the
	// message never flickers. Only the bot that originally sent the
	// message can edit it, so BotID must always be set.
	ActionEditMessage ActionType = "edit_message"
	// ActionApproveJoinRequest / ActionDeclineJoinRequest resolve a pending
	// chat_join_request (plan 008 §9.3/§9.5's join-request consumer) —
	// GroupID/UserID identify the request exactly like every other
	// membership action. Names match the plan document's own §16 event
	// list verbatim.
	ActionApproveJoinRequest ActionType = "approve_join_request"
	ActionDeclineJoinRequest ActionType = "decline_join_request"
)

// Priority Action Queue tiers (prog.md §19).
const (
	PriorityCritical = "critical"
	PriorityNormal   = "normal"
	PriorityLow      = "low"
)

// ActionSubject returns the concrete NATS subject to publish this request
// on — one of the three Priority Action Queue tiers, so a burst of
// low-priority actions (e.g. welcome messages) can never queue behind, and
// delay, a critical one (e.g. a ban) during overload (prog.md §19).
func (r ActionRequest) ActionSubject() string {
	p := r.Priority
	if p == "" {
		p = defaultPriorityFor(r.Action)
	}
	switch p {
	case PriorityCritical:
		return fmt.Sprintf(SubjectActionCriticalFmt, r.GroupID)
	case PriorityLow:
		return fmt.Sprintf(SubjectActionLowFmt, r.GroupID)
	default:
		return fmt.Sprintf(SubjectActionNormalFmt, r.GroupID)
	}
}

// defaultPriorityFor classifies an action by its inherent urgency when the
// producer didn't set an explicit Priority.
func defaultPriorityFor(action ActionType) string {
	switch action {
	case ActionDelete, ActionBan, ActionKick, ActionMute, ActionGlobalBan, ActionLockGroup, ActionPromote, ActionDemote:
		return PriorityCritical
	case ActionWarn, ActionUnban, ActionUnlock, ActionReopenGroup, ActionPin, ActionUnpin:
		return PriorityNormal
	case ActionPurge:
		return PriorityCritical
	default:
		return PriorityNormal
	}
}

// ── Violations ────────────────────────────────────────────────────────────────

type ViolationType string

const (
	ViolationProfanity  ViolationType = "profanity"
	ViolationLink       ViolationType = "link_spam"
	ViolationLongText   ViolationType = "long_text"
	ViolationFlood      ViolationType = "flood"
	ViolationCrossGroup ViolationType = "cross_group_spam"
	ViolationDuplicate  ViolationType = "duplicate"
	ViolationNSFW       ViolationType = "nsfw"
	ViolationRaid       ViolationType = "raid"
	ViolationForwarded  ViolationType = "forwarded"
	ViolationHashtag    ViolationType = "hashtag_spam"
	ViolationInlineBot  ViolationType = "inline_bot"

	// Lock & advanced-settings expansion (2026-07-28, closes the Rose/
	// DigiAnti gap — see rules/checks_lang.go for the rules that produce
	// these). ViolationDuplicate above is reused for the in-group
	// duplicate-message lock rather than adding a near-identical type.
	ViolationCyrillic    ViolationType = "cyrillic_text"
	ViolationEnglishText ViolationType = "english_text"
	ViolationPersianText ViolationType = "persian_text"
	ViolationZalgo       ViolationType = "zalgo_text"
	ViolationEmoji       ViolationType = "excess_emoji"
	ViolationMention     ViolationType = "mention_spam"
)

type Violation struct {
	Type     ViolationType `json:"type"`
	Detail   string        `json:"detail"`
	Severity int           `json:"severity"` // 1=warn+delete 2=mute 3=ban
	// Rule/RuleVersion identify which Rule Engine plugin produced this
	// violation (prog.md §23's audit explainability requirement) — set by
	// message-analyzer's rules package, empty for violations synthesized
	// elsewhere (e.g. nsfw-scanner, which isn't part of that Rule Engine).
	Rule        string `json:"rule,omitempty"`
	RuleVersion string `json:"rule_version,omitempty"`
	// Confidence (phase 3K, prog.md §45) is how trustworthy this specific
	// finding is — nil means "unscored", which BuildActionsFromViolations
	// treats identically to today's pre-3K behavior (auto-act on it). Only
	// set by rules whose signal is heuristic/pattern-based rather than a
	// deterministic match; a Violation with Confidence below the analyzer's
	// configured threshold is held in the Review Queue instead of driving
	// an automatic action. This reuses the same *float64 convention
	// ActionRequest.Confidence/pgstore.AuditEntry.Confidence already had —
	// see BuildActionsFromViolations for where it starts flowing into them.
	Confidence *float64 `json:"confidence,omitempty"`
	// PolicyKey (plan 019 §Target Architecture, plan 026) names which
	// per-feature PolicySpec governs this violation's punishment — empty
	// (every violation any rule produces today) means "no policy, use the
	// Severity fallback ladder below," exactly today's behavior. No
	// built-in rule sets this yet; see BuildActionsFromViolations's policies
	// parameter for where it starts being read.
	PolicyKey PolicyKey `json:"policy_key,omitempty"`
}

// BuildActionsFromViolations maps a message's violations to the
// ActionRequest(s) its strongest one drives — severity 1 = delete+warn,
// 2 = delete+mute, 3 = global ban. Exported (moved here from
// message-analyzer, its only caller until phase 3K) because
// command-handler's Review Queue "approve" flow needs the exact same
// mapping when an admin manually approves a held violation, without a
// cross-service import. Every field this uses (event.ChatID/UserID/
// MessageID) is safe to synthesize from stored data, not just a live
// TextEvent.
//
// policies (plan 019 §Target Architecture, plan 026) is an optional
// per-group policy lookup: when the strongest violation has a non-empty
// PolicyKey AND policies[key] exists AND is Enabled, the action comes from
// that PolicySpec instead of the severity ladder below. A nil policies map
// (every existing caller passes nil — no built-in rule sets PolicyKey yet)
// or a miss/disabled entry falls through to exactly today's severity
// behavior, unchanged. Plan 019's own Failure Handling clause: an
// unavailable/invalid policy must fall back, never drop the violation.
func BuildActionsFromViolations(event TextEvent, violations []Violation, policies map[PolicyKey]PolicySpec) []ActionRequest {
	if len(violations) == 0 {
		return nil
	}
	maxSev := 0
	var worst Violation
	for _, v := range violations {
		if v.Severity > maxSev {
			maxSev = v.Severity
			worst = v
		}
	}
	reason := string(worst.Type) + ": " + worst.Detail
	// RuleName/RuleVersion/Confidence (prog.md §23/§45) identify which
	// Rule Engine plugin drove this decision and how confident it was,
	// threaded through to action-worker's audit log.

	if worst.PolicyKey != "" {
		if spec, ok := policies[worst.PolicyKey]; ok && spec.Enabled {
			return actionsFromPolicy(event, worst, spec, reason)
		}
	}

	switch maxSev {
	case 1:
		return []ActionRequest{
			{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: ActionDelete, Reason: reason, RuleName: worst.Rule, RuleVersion: worst.RuleVersion, Confidence: worst.Confidence},
			{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: ActionWarn, Reason: reason, RuleName: worst.Rule, RuleVersion: worst.RuleVersion, Confidence: worst.Confidence},
		}
	case 2:
		return []ActionRequest{
			{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: ActionDelete, Reason: reason, RuleName: worst.Rule, RuleVersion: worst.RuleVersion, Confidence: worst.Confidence},
			{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: ActionMute, Reason: reason, Duration: 3600, RuleName: worst.Rule, RuleVersion: worst.RuleVersion, Confidence: worst.Confidence},
		}
	case 3:
		return []ActionRequest{
			{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: ActionGlobalBan, Reason: reason, Global: true, RuleName: worst.Rule, RuleVersion: worst.RuleVersion, Confidence: worst.Confidence},
		}
	}
	return nil
}

// actionsFromPolicy builds the ActionRequest(s) an enabled PolicySpec
// drives — Delete is independent of Action (plan 019: a mute policy can
// also delete the triggering message), matching the existing severity-2
// path's own dual-action shape.
func actionsFromPolicy(event TextEvent, worst Violation, spec PolicySpec, reason string) []ActionRequest {
	var actions []ActionRequest
	if spec.Delete {
		actions = append(actions, ActionRequest{
			GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID,
			Action: ActionDelete, Reason: reason, RuleName: worst.Rule, RuleVersion: worst.RuleVersion, Confidence: worst.Confidence,
		})
	}
	if actionType, ok := spec.Action.ToActionType(); ok {
		// Deliberately group-scoped, even for PolicyActionBan — the
		// existing severity-3 fallback's ActionGlobalBan (ban across every
		// group this bot serves) is a distinct, more drastic action Plan
		// 019's own enum doesn't separately name; a per-feature policy's
		// "ban" means "ban in this group," not "ban everywhere."
		actions = append(actions, ActionRequest{
			GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID,
			Action: actionType, Reason: reason, Duration: int(spec.Duration),
			RuleName: worst.Rule, RuleVersion: worst.RuleVersion, Confidence: worst.Confidence,
		})
	}
	return actions
}

// ── Misc ──────────────────────────────────────────────────────────────────────

type MessageEntity struct {
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
	URL    string `json:"url,omitempty"`
}

// ── Behavior Intelligence (plan 008 §7) ─────────────────────────────────────

// BehaviorSignalEvent is a single observed behavior fact — never raw
// message text (plan 008 §7.1/§7.3's privacy principle: TextHash/SimHash
// carry enough for cross-signal correlation without the content itself).
// Producers across the codebase publish these best-effort; behavior-analyzer
// is the only consumer, aggregating them into PostgreSQL's
// user_behavior_profiles/user_group_behavior/behavior_daily/
// behavior_incidents tables.
type BehaviorSignalEvent struct {
	Envelope    EventEnvelope  `json:"envelope"`
	UserID      int64          `json:"user_id"`
	GroupID     int64          `json:"group_id,omitempty"`
	MessageID   int64          `json:"message_id,omitempty"`
	Timestamp   time.Time      `json:"timestamp"`
	SignalType  string         `json:"signal_type"`
	Weight      float64        `json:"weight,omitempty"`
	RuleName    string         `json:"rule_name,omitempty"`
	RuleVersion string         `json:"rule_version,omitempty"`
	Confidence  *float64       `json:"confidence,omitempty"`
	TextHash    string         `json:"text_hash,omitempty"`
	SimHash     string         `json:"sim_hash,omitempty"`
	Domains     []string       `json:"domains,omitempty"`
	MessageType string         `json:"message_type,omitempty"`
	IsForwarded bool           `json:"is_forwarded,omitempty"`
	IsInline    bool           `json:"is_inline,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

// BehaviorSignalType — plan 008 §7.3's sample signal list. Not an
// exhaustive enum (Metadata/SignalType stay plain strings so a new signal
// never needs a schema change), just the well-known values every producer
// in this codebase currently emits.
const (
	SignalMessageSeen        = "message_seen"
	SignalFloodHit           = "flood_hit"
	SignalDuplicateHit       = "duplicate_hit"
	SignalCrossGroupCampaign = "cross_group_campaign"
	SignalLinkSpam           = "link_spam"
	SignalNSFWHit            = "nsfw_hit"
	SignalRaidParticipant    = "raid_participant"
	SignalWarnReceived       = "warn_received"
	SignalBanReceived        = "ban_received"
	SignalReviewApproved     = "review_approved"
	SignalReviewDismissed    = "review_dismissed"
	SignalCaptchaFailed      = "captcha_failed"
	SignalCaptchaPassed      = "captcha_passed"
	SignalInviteAbuse        = "invite_abuse"
	// SignalRuleViolation is the fallback for a Rule Engine violation whose
	// RuleName doesn't map onto one of the more specific signal types
	// above — every violation still gets recorded (plan 008 §7.4: "همهٔ
	// رفتار یک کاربر قابل مشاهده باشد"), just under a generic bucket
	// instead of a guessed-at specific one.
	SignalRuleViolation = "rule_violation"
)

// NATS subjects — single source of truth
const (
	// SubjectRaw is the wildcard used for stream capture and for the
	// dispatcher's consumer filter — it matches every bot's raw updates.
	SubjectRaw = "telegram.updates.raw.*"
	// SubjectRawFmt builds the concrete per-bot publish subject:
	// fmt.Sprintf(SubjectRawFmt, botLabel), e.g. "telegram.updates.raw.bot1".
	SubjectRawFmt          = "telegram.updates.raw.%s"
	SubjectText            = "events.message.text"
	SubjectCommand         = "events.message.command"
	SubjectMedia           = "events.message.media"
	SubjectChatAction      = "events.chat.action"
	SubjectChannelPost     = "events.channel.post"
	SubjectChatJoinRequest = "events.chat.join_request"

	// SubjectActionExecuted/SubjectActionFailed (Plan 011 §6.3) carry
	// ActionOutcomeEvent — a request publishing to action.queue.* is not a
	// result; these are.
	SubjectActionExecuted = "v1.action.executed"
	SubjectActionFailed   = "v1.action.failed"

	// SubjectMessageObserved (Plan 011 §6.1) follows the newer v1.* naming
	// this project's Bot Registry events already use (SubjectBotRegistered
	// etc.), not the older events.* scheme — the master plan's own explicit
	// choice for this whole new event family (v1.tg.message.observed,
	// v1.group.profile.*, ...). Already covered by natsclient's existing
	// "v1.>" stream subject, no stream config change needed.
	SubjectMessageObserved = "v1.tg.message.observed"

	// SubjectMessageReactionChanged/SubjectMessageReactionCountChanged
	// (Plan 011 §6.2) — the non-anonymous and anonymous reaction update
	// families Telegram sends as two distinct update types.
	SubjectMessageReactionChanged      = "v1.tg.message.reaction.changed"
	SubjectMessageReactionCountChanged = "v1.tg.message.reaction_count.changed"
	// SubjectPanelCallback carries /panel inline-keyboard button presses —
	// kept separate from SubjectCommand since a callback references an
	// existing message rather than being a freshly typed command.
	SubjectPanelCallback = "events.panel.callback"
	// SubjectJoinGateCallback carries captcha/forced-join verify-button
	// presses (phase 3H) — same reasoning as SubjectPanelCallback.
	SubjectJoinGateCallback = "events.joingate.callback"
	SubjectHashed           = "stream.message.hashed"
	SubjectProfile          = "events.user.profile"
	SubjectUtility          = "events.message.utility"
	SubjectMarket           = "events.market.updated"
	// SubjectBehaviorSignal carries BehaviorSignalEvent (plan 008 §7.3) —
	// consumed by the behavior-analyzer service only; producers across the
	// codebase (message-analyzer, action-worker, events-manager) publish to
	// it best-effort, same non-blocking convention as every other
	// observability-only signal in this project.
	SubjectBehaviorSignal = "events.behavior.signal"

	// Priority Action Queue (prog.md §19) — three tiers so a burst of
	// low-priority actions can never delay a critical one. Producers use
	// ActionRequest.ActionSubject() rather than these constants directly.
	SubjectActionCriticalFmt = "action.queue.critical.%d"
	SubjectActionNormalFmt   = "action.queue.normal.%d"
	SubjectActionLowFmt      = "action.queue.low.%d"

	// Bot Registry events (prog.md §7) — best-effort JetStream notifications
	// so gateway/action-worker instances can react to ownership/membership
	// changes; every reader still falls back to a live Redis/Postgres read
	// on its own, so these are an optimization, not a durability requirement.
	SubjectBotRegistered          = "v1.bot.registered"
	SubjectBotHealthUpdated       = "v1.bot.health.updated"
	SubjectBotGroupJoined         = "v1.bot.group.joined"
	SubjectBotGroupLeft           = "v1.bot.group.left"
	SubjectBotGroupPermsUpdated   = "v1.bot.group.permissions.updated"
	SubjectGroupIngressChanged    = "v1.group.ingress.changed"
	SubjectGroupCandidatesChanged = "v1.group.action_candidates.changed"

	// SubjectRulesChangedFmt (plan 009 §15.3, reserved by plan 023 Phase E
	// Step 3) is the future Rule Snapshot invalidation subject — per-group,
	// matching every other %d-formatted subject in this block. Reserved
	// only: nothing publishes or subscribes to this yet. shared/rulesnapshot
	// currently invalidates by refreshing its own Redis cache directly, not
	// via NATS; a publisher (likely the not-yet-built rule-management
	// command/panel from Plan 009 Phase F) can format this without
	// re-deriving the naming convention once it exists.
	SubjectRulesChangedFmt = "v1.rules.changed.%d"

	StreamName = "TELEGRAM"
)

// BotGroupEvent is published on SubjectBotGroupJoined/Left/PermsUpdated.
type BotGroupEvent struct {
	BotID       int64 `json:"bot_id"`
	GroupID     int64 `json:"group_id"`
	CanBan      bool  `json:"can_ban,omitempty"`
	CanMute     bool  `json:"can_mute,omitempty"`
	CanDelete   bool  `json:"can_delete,omitempty"`
	CanRestrict bool  `json:"can_restrict,omitempty"`
}

// GroupIngressChangedEvent is published on SubjectGroupIngressChanged
// whenever a group's ingress lease is freshly acquired by a bot.
type GroupIngressChangedEvent struct {
	GroupID      int64 `json:"group_id"`
	BotID        int64 `json:"bot_id"`
	FencingToken int64 `json:"fencing_token"`
}

// ── Cross-service durable scheduled tasks (prog.md §22) ─────────────────────
// Most scheduler.Store task types (delete_message, reopen_group,
// revert_setting) are scheduled and handled by the same service
// (action-worker) and so stay private there. TaskTypeCaptchaTimeout is
// scheduled by events-manager but handled by action-worker (only it holds
// Telegram clients) — the type string and payload shape live here, the one
// place both services already depend on, so they can't silently drift out
// of sync with each other.
const TaskTypeCaptchaTimeout = "captcha_timeout"

type CaptchaTimeoutTask struct {
	GroupID int64 `json:"group_id"`
	UserID  int64 `json:"user_id"`
}

// TaskTypePanelTimeout — scheduled by command-handler every time it edits
// an open /panel/pv/superpanel message (see cmdhandler.publishPanelEdit),
// handled by action-worker (only it holds Telegram clients). Text is
// carried pre-localized rather than looked up by action-worker itself —
// action-worker has no shared/locale dependency anywhere, same convention
// sendWarnMessage's callers already follow (pre-built text in, never a
// locale key).
const TaskTypePanelTimeout = "panel_timeout"

type PanelTimeoutTask struct {
	ChatID    int64  `json:"chat_id"`
	MessageID int64  `json:"message_id"`
	BotID     int64  `json:"bot_id"`
	Text      string `json:"text"`
}

// TaskTypeJoinRequestTimeout — scheduled by events-manager's join-request
// consumer when a captcha-gated chat_join_request goes unanswered, handled
// by action-worker (only it holds Telegram clients, needed for
// declineChatJoinRequest).
const TaskTypeJoinRequestTimeout = "join_request_timeout"

type JoinRequestTimeoutTask struct {
	GroupID int64 `json:"group_id"`
	UserID  int64 `json:"user_id"`
}

// TaskTypeEmergencyExpire — scheduled by command-handler's /underattack,
// handled by action-worker. Deactivation itself is Redis-TTL-driven (plan
// 008 §9.4: "Redis runtime TTL + Mongo policy durable" — survives a
// scheduler outage on its own); this task is only the audit/notification
// half, sending "emergency mode ended" once the TTL actually elapses. If
// /noattack already cleared it manually first, action-worker finds
// emergency already inactive and skips the notification instead of sending
// a stale one.
const TaskTypeEmergencyExpire = "emergency_expire"

type EmergencyExpireTask struct {
	GroupID int64 `json:"group_id"`
	// Text is pre-localized by the scheduling caller (command-handler,
	// which has shared/locale access) — action-worker has no locale
	// dependency anywhere, same convention as PanelTimeoutTask.Text.
	Text string `json:"text"`
}

// TaskTypeScheduledPost — scheduled by command-handler when a post is
// created (and by action-worker itself for the next occurrence of a
// recurring post), handled by action-worker (needs a Telegram client).
const TaskTypeScheduledPost = "scheduled_post"

type ScheduledPostTask struct {
	PostID int64 `json:"post_id"`
}

// TaskTypeNightModeCheck — a self-rescheduling task (plan 008 §11.2):
// scheduled by command-handler for the first transition when Night Mode
// is enabled, then by action-worker itself for every subsequent
// transition after each fire. ShouldLock is the specific transition this
// firing was scheduled for, computed once by NextNightModeTransition at
// schedule time — the handler never needs to recompute "am I locking or
// reopening" itself, only what comes *after*.
const TaskTypeNightModeCheck = "night_mode_check"

type NightModeCheckTask struct {
	GroupID    int64 `json:"group_id"`
	ShouldLock bool  `json:"should_lock"`
}

// TaskTypeLotteryDraw — scheduled by command-handler when a lottery is
// created (at its ends_at) and by /endlottery for an early manual draw,
// handled by action-worker (needs a Telegram client to announce winners).
const TaskTypeLotteryDraw = "lottery_draw"

type LotteryDrawTask struct {
	LotteryID int64 `json:"lottery_id"`
	// ResultTemplate/EmptyTemplate are pre-localized by the scheduling
	// caller (command-handler, which has shared/locale access) — same
	// convention as EmergencyExpireTask.Text, action-worker has no locale
	// dependency anywhere. ResultTemplate takes (prize, winners) via
	// fmt.Sprintf, EmptyTemplate (no entries at draw time) takes (prize).
	ResultTemplate string `json:"result_template"`
	EmptyTemplate  string `json:"empty_template"`
}

// NextNightModeTransition returns the next wall-clock time (in tz) that
// Night Mode should change state after now, and whether that transition
// is a lock (true) or a reopen (false). startHour/endHour are 0-23;
// endHour <= startHour means the window wraps past midnight (e.g. 23 ->
// 7 means "locked from 23:00 to 07:00"). Uses time.Date against a named
// time.Location so DST transitions are handled correctly by the standard
// library rather than a hand-rolled offset calculation.
func NextNightModeTransition(now time.Time, startHour, endHour int, tz string) (time.Time, bool) {
	loc, err := time.LoadLocation(tz)
	if err != nil || loc == nil {
		loc = time.UTC
	}
	local := now.In(loc)
	todayStart := time.Date(local.Year(), local.Month(), local.Day(), startHour, 0, 0, 0, loc)
	todayEnd := time.Date(local.Year(), local.Month(), local.Day(), endHour, 0, 0, 0, loc)

	if endHour <= startHour {
		// Window wraps past midnight (e.g. 23 -> 7): any "now" before
		// today's end hour is necessarily still inside the tail of last
		// night's window (today's own start hour is later, in the
		// evening) — so checking todayEnd first, before todayStart,
		// correctly handles the early-morning case without needing to
		// compute yesterday's start explicitly.
		switch {
		case local.Before(todayEnd):
			return todayEnd, false
		case local.Before(todayStart):
			return todayStart, true
		default:
			return todayEnd.Add(24 * time.Hour), false
		}
	}

	// Same-day window: [todayStart, todayEnd).
	switch {
	case local.Before(todayStart):
		return todayStart, true
	case local.Before(todayEnd):
		return todayEnd, false
	default:
		return todayStart.Add(24 * time.Hour), true
	}
}
