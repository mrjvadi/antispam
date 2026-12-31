package models

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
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
	ActionID string     `json:"action_id"`
	GroupID  int64      `json:"group_id"`
	Action   ActionType `json:"action"`
	Outcome  string     `json:"outcome"` // succeeded|already_applied|failed|immune_blocked|unknown_blocked|duplicate|pause_drop|superseded|uncertain
	Source   string     `json:"source"`  // the request's Producer when set, else legacy rule|admin_command
	// Producer/DecisionID/ActorID/UserID/AuthorID carry the request's
	// origin contract (see ActionRequest) into the outcome, so a terminal
	// disposition — including an immunity-blocked one — is attributable
	// without joining the audit log. Metadata only, like the rest of this
	// event: no Reason text.
	Producer      string `json:"producer,omitempty"`
	DecisionID    string `json:"decision_id,omitempty"`
	ActorID       int64  `json:"actor_id,omitempty"`
	UserID        int64  `json:"user_id,omitempty"`
	AuthorID      int64  `json:"author_id,omitempty"`
	AffectedCount int    `json:"affected_count,omitempty"`
	TelegramClass string `json:"telegram_class,omitempty"`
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
	UpdateID  int64  `json:"update_id"`
	MessageID int64  `json:"message_id"`
	ChatID    int64  `json:"chat_id"`
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	// DispatchedAtUS is when dispatcher routed this event, in Unix
	// microseconds. Unlike Date — which Telegram stamps in whole seconds on
	// its own servers — this is taken on our own host, so the difference
	// between it and a later reading on the same host is a real elapsed
	// time. Clock skew cancels out, which matters here: this server's clock
	// is not NTP-synced (UDP/123 is blocked outbound), so anything measured
	// against Telegram's timestamp carries that skew as fake latency.
	DispatchedAtUS int64 `json:"dispatched_at_us,omitempty"`
	// FirstName is populated for private-chat commands, where the reply is
	// addressed to the person by name ("سلام Mr Javadi عزیز"). Group
	// routing leaves it empty — nothing there greets anyone by name, and
	// carrying it would put a display name on every message event for no
	// consumer.
	FirstName   string          `json:"first_name,omitempty"`
	Text        string          `json:"text"`
	Date        int64           `json:"date"`
	Entities    []MessageEntity `json:"entities,omitempty"`
	IsForwarded bool            `json:"is_forwarded,omitempty"`
	// MessageThreadID (2026-08-18) is a forum topic's message_thread_id
	// when present — see dispatcher's rawMessage field of the same name
	// and groupsettings.Settings.TopicOverrides/EffectiveLock, which is
	// what actually consumes this on the message-analyzer side.
	MessageThreadID int64 `json:"message_thread_id,omitempty"`
	// ForwardSource (plan 089 Phase 2, فوروارد مجاز) is set only for a
	// channel-origin forward (Telegram's forward_origin type "channel") —
	// "@username" when the channel has one, else its numeric chat id as a
	// string. Empty for a non-forward, or a forward from a user/hidden
	// user (Telegram gives no "source chat" identity to whitelist there).
	// ForwardedRule checks this against Settings.AllowedForwardSources.
	ForwardSource string `json:"forward_source,omitempty"`
	// ForwardOriginType (2026-08-29, "قفل فوروارد" mode picker) is set only
	// for a forward: Telegram's real forward_origin "type" discriminator —
	// "user", "hidden_user", "chat", or "channel" (Bot API 7.0+'s
	// MessageOrigin union; see dispatcher's forwardOriginType) — or "" when
	// IsForwarded is true but the origin couldn't be parsed (e.g. a legacy
	// forward_date-only forward with no forward_origin at all). A different
	// job from ForwardSource above: that field is a specific channel's
	// IDENTITY for the AllowedForwardSources exemption allowlist; this one
	// is the coarse origin CATEGORY groupsettings.Settings.ForwardLockMode
	// filters on ("all"/"channel"/"user"). ForwardedRule consults both,
	// against different settings, in that order (allowlist first).
	ForwardOriginType string `json:"forward_origin_type,omitempty"`
	IsInlineBot       bool   `json:"is_inline_bot,omitempty"` // sent via an inline bot (via_bot present)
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
	// IsAnonymousAdmin (2026-08-31) is set when this message was sent "as
	// the group" via Telegram's anonymous-admin feature — sender_chat
	// present with sender_chat.id == chat.id, or From.ID being Telegram's
	// fixed GroupAnonymousBot pseudo-id (see dispatcher's
	// isAnonymousAdminSender). UserID above is that same fixed pseudo-id
	// in this case, never the real admin's own id, so any "must be a group
	// admin" permission check must treat this flag as equivalent to
	// isGroupAdmin returning true rather than looking UserID up in an
	// admin list — command-handler's checkCapability is the one place that
	// does this (see its own doc comment). This is a distinct concern from
	// groupsettings.Settings.BlockAnonymousAdmin (the "هویت مخفی" content
	// lock), which deliberately blocks anonymous-style posting outright
	// and does not consult this field.
	IsAnonymousAdmin bool `json:"is_anonymous_admin,omitempty"`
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
	// ReplyMediaUniqueID identifies the exact Telegram media object being
	// replied to. Unlike file_id it is stable across bots and resends, so
	// /filter can block that same photo/video/file/sticker reliably.
	ReplyMediaUniqueID string `json:"reply_media_unique_id,omitempty"`
	ReplyMediaType     string `json:"reply_media_type,omitempty"`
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
	UpdateID  int64 `json:"update_id"`
	ChatID    int64 `json:"chat_id"`
	MessageID int64 `json:"message_id"` // the panel message being acted on
	UserID    int64 `json:"user_id"`    // who clicked
	// Username/FirstName identify the clicker for callbacks whose reply
	// addresses them by name — the /start language picker, whose welcome
	// greets the user. Empty for every other callback, which needs only
	// UserID.
	Username        string `json:"username,omitempty"`
	FirstName       string `json:"first_name,omitempty"`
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
	UpdateID     int64  `json:"update_id"`
	MessageID    int64  `json:"message_id"`
	ChatID       int64  `json:"chat_id"`
	UserID       int64  `json:"user_id"`
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id,omitempty"`
	MediaType    string `json:"media_type"` // photo, video, document, sticker, gif
	Date         int64  `json:"date"`
	IsForwarded  bool   `json:"is_forwarded,omitempty"`
	IsInlineBot  bool   `json:"is_inline_bot,omitempty"`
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
	// ActorID (plan 090) is the human admin who issued the command behind
	// this request — 0 for every action with no human actor (an automated
	// Rule Engine/severity-ladder/warn-escalation/captcha/tabchi action,
	// none of which set this). Set by command-handler at the two places an
	// admin-issued moderation command actually builds an ActionRequest
	// (services/command-handler/cmdhandler/handler.go's legacy generic
	// tail, and shared/commandengine/executor.Execute — the live path for
	// every migrated command including ban/mute). First real consumer:
	// action-worker's Anti-Betrayal hook, which must count only genuine
	// admin bans/mutes toward a rogue-admin threshold, never an automated
	// one — see worker.go's own antiBetrayalHook.
	ActorID int64 `json:"actor_id,omitempty"`
	// Producer is the typed origin of this request (fix-COURT.md packages
	// 1/2/5): which service/path decided it, e.g. "message-analyzer/rule",
	// "command-handler/manual", "command-handler/federation",
	// "scheduler/captcha-timeout", "action-worker/global-ban". It is the
	// only origin signal action-worker's final immunity gate, audit log
	// and outcome event may trust — an empty RuleName must never again be
	// guessed to mean "a direct admin command". A named service delete
	// (command-message cleanup, panel/bot-message cleanup) carries one
	// of the exact named service producers below — never a substring or
	// a Reason label a punitive delete could claim; every other
	// delete/purge is punitive and immunity-gated. A punitive request
	// with no Producer at all is rejected at the execution boundary.
	Producer string `json:"producer,omitempty"`
	// DecisionID identifies the one moderation decision behind this
	// request (an update/callback/command/task instance), distinct from
	// IdempotencyKey: a redelivery of the same decision repeats it, a new
	// decision against the same user (e.g. a re-ban after an unban)
	// carries a new one, which is what lets action-worker's dedup tell
	// the two apart inside its TTL.
	DecisionID string `json:"decision_id,omitempty"`
	// AuthorID is the author of the message(s) a delete/purge targets —
	// the person immunity must be checked for. UserID alone cannot carry
	// this: several delete producers historically left it 0, and a manual
	// delete's UserID may name the target while the replied-to message
	// belongs to someone else. 0 means "author unknown", which the final
	// gate treats as immunity-unknown (fail-closed) for a punitive
	// delete/purge, never as "not immune".
	AuthorID int64 `json:"author_id,omitempty"`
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
	// DocumentContent/DocumentFilename, set only for ActionSendDocument,
	// carry a freshly-uploaded (not file_id-reused) document's raw bytes
	// and name — Reason doubles as the caption, same convention as
	// PhotoFileID above. Go's encoding/json marshals []byte as base64
	// automatically, so this travels over NATS JetStream like any other
	// ActionRequest field; see MaxDocumentContentBytes for the size
	// ceiling that keeps the base64-inflated payload safely under NATS's
	// (default, un-overridden — see docker-compose.yml's own comment on
	// why) 1 MiB max_payload. First real use: /backup (backup.go), whose
	// JSON export used to just fail outright once it passed Telegram's
	// own 4096-char text-message limit.
	DocumentContent  []byte `json:"document_content,omitempty"`
	DocumentFilename string `json:"document_filename,omitempty"`
	// MessageIDs, set only for ActionPurge, is the full list of message
	// ids to bulk-delete — MessageID (singular) is unused for this action.
	MessageIDs []int64 `json:"message_ids,omitempty"`
	// ReplyMarkup, set only for ActionSendMessage/ActionSendPhoto, is a raw
	// JSON-encoded Telegram inline keyboard
	// (`{"inline_keyboard":[[...]]}`) — passed through to the Bot API's
	// reply_markup parameter untouched.
	ReplyMarkup string `json:"reply_markup,omitempty"`
	// ReplyToMessageID, set for ActionSendMessage/ActionSendPhoto, threads the
	// send as a Telegram reply to that message (e.g. command responses or
	// /report quoting the reported message) instead of a plain top-level send.
	ReplyToMessageID int64 `json:"reply_to_message_id,omitempty"`
	// InteractivePanel marks a newly-sent /panel, private panel, or
	// /superpanel message. Panels are excluded from ordinary bot-message
	// dedup/auto-delete and instead use a sliding five-minute idle timeout.
	InteractivePanel bool `json:"interactive_panel,omitempty"`
	// DeleteAfterSeconds controls message lifecycle for this request. For a
	// send action it deletes the message produced by Telegram after the
	// delay; for ActionDelete it delays deletion of MessageID instead of
	// deleting it immediately. Zero inherits the action-worker/group default.
	DeleteAfterSeconds int `json:"delete_after_seconds,omitempty"`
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
	// the chat, so it needs no auto-delete task.
	//
	// The producer is appendAutoNotice: every *automated* moderation
	// notice goes ephemeral (2026-08-21 user request), so the offender
	// sees why their message vanished without the whole group watching
	// them get told off. Admin command confirmations are deliberately
	// NOT ephemeral — those are a public record of a human's decision.
	//
	// Telegram does not guarantee delivery of an ephemeral message ("it
	// is not guaranteed that the user will receive the message,
	// especially if they are offline"), so nothing may depend on it
	// arriving. That is fine for a courtesy notice — the enforcement
	// (delete/mute/ban) is a separate ActionRequest that lands
	// regardless — and it is exactly why the join-gate prompts (captcha,
	// forced-join) are NOT ephemeral: a user who never receives the
	// button would stay muted forever.
	Ephemeral      bool  `json:"ephemeral,omitempty"`
	ReceiverUserID int64 `json:"receiver_user_id,omitempty"`
	// ConfirmText, when set, is a user-facing confirmation action-worker
	// sends **after** this action has actually executed (2026-08-21 user
	// request: "اول باید اکشن انجام بشه بعد پیام ارسال بشه").
	//
	// Command-handler used to publish the confirmation as its own separate
	// ActionRequest immediately after publishing the action itself. Both
	// then raced through the action queues, so the group routinely saw
	// "user X was banned" before — or without — the ban actually landing.
	// Carrying the text on the request fixes the order by construction,
	// and means a failed action produces no false confirmation at all.
	ConfirmText string `json:"confirm_text,omitempty"`
	// CustomTitle, set only for ActionPromote, is the custom admin title
	// to apply after promotion — «ارتقا پشمک شمشیری» promotes and titles
	// in one command. Telegram caps this at 16 characters.
	CustomTitle string `json:"custom_title,omitempty"`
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
	// AllowInviteWhileMuted, set only for ActionMute, keeps can_invite_users
	// true while every other ChatPermissions flag is muted off. Found
	// 2026-08-15: forced-add's join-gate mute previously used the same
	// all-flags-false payload as a punitive rule-engine mute, which also
	// revokes the ability to invite others — but forced-add's entire
	// mechanism is "invite N people to get unmuted," so a strict mute made
	// the gate impossible for the muted member to ever satisfy themselves.
	AllowInviteWhileMuted bool `json:"allow_invite_while_muted,omitempty"`
	// PermissionFlag/PermissionValue, set only for ActionSetChatPermission,
	// name one Telegram ChatPermissions JSON field (e.g. "can_send_photos",
	// matching groupsettings.ChatPermissionsSnapshot's own json tags) and
	// the value to set it to — see ActionSetChatPermission's own doc
	// comment for why the other 15 flags are never touched by this.
	PermissionFlag  string `json:"permission_flag,omitempty"`
	PermissionValue bool   `json:"permission_value,omitempty"`
	// ReceiveLatencyUS/ProcessingLatencyUS, set only for ActionPing, are
	// measured by command-handler (the only component that knows both the
	// originating Telegram message's own timestamp and how long its own
	// handling took) before publishing — action-worker measures the third
	// leg (actual Telegram send latency) itself, since only the component
	// making the API call can time it, then combines all three into the
	// final edited message text.
	//
	// MICROseconds, not milliseconds (corrected 2026-08-23 from a live
	// report that /ping always showed "پردازش: 0.000 ثانیه"). The value was
	// never wrong — command-handler's own handling of a ping really does
	// take a few hundred microseconds — but .Milliseconds() truncates
	// toward zero, so the entire measurement was thrown away before it was
	// ever sent. A timing field whose unit is coarser than the thing it
	// times can only ever report zero.
	ReceiveLatencyUS    int64 `json:"receive_latency_us,omitempty"`
	ProcessingLatencyUS int64 `json:"processing_latency_us,omitempty"`
	// PingDetailed asks for the full per-leg breakdown instead of the
	// one-line "the bot is online" answer (2026-08-23 user request:
	// "پینگ برای مالک به پایین اینجوری نمایش داده بشه").
	//
	// Set only for the bot's own root admin. Everyone from a group's owner
	// downwards gets the short form: the leg breakdown exists to tell the
	// operator which hop is slow, and to anyone else it is four numbers
	// that answer a question they did not ask.
	PingDetailed bool `json:"ping_detailed,omitempty"`
	// QueueLatencyUS is dispatcher → command-handler: NATS transit plus
	// whatever the consumer was busy with. Both ends are read on the same
	// host, so this is exact regardless of clock sync — it is the only leg
	// of the four that measures this system's own responsiveness rather
	// than the internet's.
	QueueLatencyUS int64 `json:"queue_latency_us,omitempty"`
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

// MaxDocumentContentBytes caps ActionRequest.DocumentContent's raw size —
// base64 inflates it by ~1/3 once JSON-marshaled, so this stays well
// under NATS JetStream's default (un-overridden) 1 MiB max_payload rather
// than letting a producer discover the ceiling as a mysterious publish
// failure. 700KB raw -> ~933KB base64, leaving headroom for the rest of
// the ActionRequest envelope.
const MaxDocumentContentBytes = 700 * 1024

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

// IsPunitive reports whether this request punishes a person and must pass
// action-worker's final immunity gate (fix-COURT.md §1): ban, kick, mute,
// warn, a punitive delete/purge and a join-request decline, including a
// manual request carrying an ActorID — immunity is closed against manual
// punishment too in this cycle, and the creator is absolutely immune.
// Demote is deliberately not in this set: demoting an admin is the lawful
// first step of the two-step route (demote, then punish) and anti-betrayal
// depends on it; the gate still blocks demoting the creator specifically.
// A named service delete (see IsNamedServiceDelete) is not punitive.
func (r ActionRequest) IsPunitive() bool {
	switch r.Action {
	case ActionBan, ActionKick, ActionMute, ActionWarn, ActionGlobalBan,
		ActionDeclineJoinRequest:
		return true
	case ActionDelete, ActionPurge:
		return !r.IsNamedServiceDelete()
	default:
		return false
	}
}

// Named service-delete producers: the closed, exact list of producers
// whose deletes are service cleanup (the admin's own command message,
// the bot's own panel/prompt message, a scheduled bot-message delete, a
// join-gate prompt after verification), not punishment of an author.
// Adding a producer here is a deliberate, reviewed act; a delete whose
// Producer merely contains "cleanup"/"panel" or starts with "service:"
// is punitive and immunity-gated.
const (
	ProducerServiceCommandCleanup = "service:command-cleanup"
	ProducerServicePanelCleanup   = "service:panel-cleanup"
	ProducerServiceDeleteMessage  = "service:delete-message"
	ProducerJoinGateCleanup       = "events-manager/join-gate-cleanup"
)

var namedServiceDeleteProducers = map[string]bool{
	ProducerServiceCommandCleanup: true,
	ProducerServicePanelCleanup:   true,
	ProducerServiceDeleteMessage:  true,
	ProducerJoinGateCleanup:       true,
}

// IsNamedServiceDelete reports whether a delete is a named service
// cleanup rather than a punishment of its author. The producer name
// must match the closed list above exactly (case-sensitive); Reason
// labels never exempt a delete. Purge is never a service delete.
func (r ActionRequest) IsNamedServiceDelete() bool {
	return r.Action == ActionDelete && namedServiceDeleteProducers[r.Producer]
}

// PunitiveTargetID is the person whose immunity decides this request: the
// message author for delete/purge (AuthorID, falling back to UserID for
// producers that only ever set that), the target user for everything else.
// 0 means the target is unknown and a punitive request must fail closed.
func (r ActionRequest) PunitiveTargetID() int64 {
	if r.Action == ActionDelete || r.Action == ActionPurge {
		if r.AuthorID != 0 {
			return r.AuthorID
		}
	}
	return r.UserID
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
	// ActionSetChatPermission (2026-09-03, panel Advanced Settings →
	// «اختیارات گروه») flips exactly one of Telegram's group-wide default
	// chat permissions while preserving the other 15 — the per-flag
	// sibling of ActionLockGroup/ActionReopenGroup, which only ever set
	// every flag at once. PermissionFlag/PermissionValue carry which flag
	// and what to set it to; action-worker seeds the other 15 flags from
	// the group's own last-captured ChatPermissionsSnapshot
	// (restorePermissionsFor) so a single-flag change never resets the
	// rest of the group's permissions.
	ActionSetChatPermission ActionType = "set_chat_permission"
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
	// ActionSendDocument uploads DocumentContent fresh (no file_id reuse,
	// unlike ActionSendPhoto) under DocumentFilename — Reason = caption.
	// See DocumentContent's own doc comment for the size ceiling and the
	// /backup follow-up this was built for.
	ActionSendDocument ActionType = "send_document"
	// ActionSendRichMessage (2026-08-29) was meant to send a real
	// Telegram-rendered <table> via the self-hosted Bot API server's
	// sendRichMessage method. Found broken live 2026-09-06 and reverted
	// at its only call site (currentsettings.go, back to plain
	// ActionSendMessage HTML): the server answers sendRichMessage with
	// its own validation error rather than "method not found," so the
	// method is genuinely implemented there, but the message it actually
	// delivers has no content at all — reading it back over real MTProto
	// showed empty text. Telegram's actual, publicly-specified message
	// schema has no "rich_message"/table content type for any client to
	// render such a reply as. Left defined (worker.go's handling and
	// telegramClient.sendRichMessageResult are unreachable dead code, not
	// deleted) in case a future investigation finds a wire-format detail
	// that actually works — do not adopt this for new user-facing content
	// without first re-verifying delivery over real MTProto, not just
	// checking the HTTP call's own response.
	ActionSendRichMessage ActionType = "send_rich_message"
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
	// ActionSetGroupTitle changes the group's own Telegram title (Reason =
	// new title, 1-128 chars) via setChatTitle — plan 083. That client
	// method existed since plan 017/030's moderation-toolbox API-coverage
	// pass but had zero callers anywhere until this action/command wired
	// it up; same "built but unreachable" bug class this session found
	// repeatedly in groupsettings fields (see plans 068/072/074-076), just
	// this time in a Telegram client method instead of a settings field.
	ActionSetGroupTitle ActionType = "set_group_title"
	// ActionPing (super-admin /ping diagnostic, 2026-08-16) sends a
	// placeholder message, times that send call, then edits it to show
	// receive/processing/send latency in seconds — see
	// ReceiveLatencyUS/ProcessingLatencyUS's own doc comments and
	// action-worker's execute() ActionPing case for the full breakdown.
	ActionPing ActionType = "ping"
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
	ViolationProfanity ViolationType = "profanity"
	ViolationLink      ViolationType = "link_spam"
	ViolationLongText  ViolationType = "long_text"
	// ViolationShortText (2026-09-03) is ViolationLongText's mirror image —
	// a message below the group's configured Settings.MinTextLength. Unlike
	// long_text it only ever fires where an admin explicitly set a minimum
	// (there is no system default); see rules.ShortTextRule.
	ViolationShortText  ViolationType = "short_text"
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

	// Plan 089 Phase 2 (2026-08-16) — entity-based content locks (see
	// rules/checks_lang.go's PlainTextRule/NumbersRule/CodeRule/BoldRule/
	// ItalicRule).
	ViolationPlainText ViolationType = "plain_text"
	ViolationNumbers   ViolationType = "numbers"
	ViolationCode      ViolationType = "code_format"
	ViolationBold      ViolationType = "bold_format"
	ViolationItalic    ViolationType = "italic_format"

	// ViolationHyperlink (2026-08-29, explicit user request "قفل هایپر
	// لینک هم اضافه کن") — a text_link (masked/markdown-style) entity,
	// same entity-presence shape as Bold/Italic/Code above but distinct
	// from ViolationLink: this is specifically the "[visible text](url)"
	// evasion where the shown text hides the real destination, not any
	// pasted URL. See rules/checks_lang.go's HyperlinkRule.
	ViolationHyperlink ViolationType = "hyperlink_format"

	// spec/44-CURRENT-STATE-MAPPING.md item #2 (2026-08-25) — plain-text
	// pattern locks, complementing NumbersRule (which only catches
	// Telegram's own structural phone_number entity).
	ViolationPhone ViolationType = "phone_number_text"
	ViolationEmail ViolationType = "email_text"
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
func BuildActionsFromViolations(lang locale.Lang, event TextEvent, violations []Violation, policies map[PolicyKey]PolicySpec) []ActionRequest {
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
	// threaded through to action-worker's audit log. reason itself stays
	// internal (audit_log only) — see appendAutoNotice for the actual
	// user-facing text, added 2026-08-18 at explicit user request.

	if worst.PolicyKey != "" {
		if spec, ok := policies[worst.PolicyKey]; ok && spec.Enabled {
			return appendAutoNotice(lang, event.ChatID, displayLabel(event), actionsFromPolicy(event, worst, spec, reason))
		}
	}

	// Severity 0 is a detection-only finding — CrossGroupRule is the
	// standing example: it exists to observe advertising patterns across
	// groups and record them, never to act (see that rule's own doc
	// comment and the 2026-08-19 requirement "باید نظارت و تشخیص باشه و
	// نباید اکشنی داشته باشه"). The old severity ladder gave it nothing to
	// match on and so returned nil; the delete-only default below would
	// otherwise start deleting for it.
	if maxSev <= 0 {
		return nil
	}

	// Default when the group has configured no policy for this feature:
	// delete the message, and nothing else.
	//
	// 2026-08-22, at explicit user request ("لینک و این چیزا همشون تنظیم
	// پیش‌فرض پاک کردن باشه"). This replaces a three-step severity ladder
	// that escalated on its own — severity 1 warned, severity 2 muted for
	// an hour, and severity 3 issued an ActionGlobalBan, a ban across every
	// group this bot serves, with no admin ever having asked for it.
	//
	// A lock's job is to keep the content out. What should happen to the
	// *sender* beyond that is a judgement call belonging to the group's
	// admins, who express it with "قفل <چیز> اخطار/سکوت/مسدود" (see
	// command-handler's lockmode.go, which writes the PolicySpec consulted
	// just above). Silence is the right default: deleting a link is
	// self-explanatory, while muting or banning someone for one is a
	// decision that needs an owner.
	//
	// Severity still exists and still ranks violations — it picks `worst`
	// above, and drives the audit trail — it simply no longer selects a
	// punishment by itself.
	return appendAutoNotice(lang, event.ChatID, displayLabel(event), []ActionRequest{
		{GroupID: event.ChatID, UserID: event.UserID, AuthorID: event.UserID, MessageID: event.MessageID,
			Action: ActionDelete, Reason: reason,
			RuleName: worst.Rule, RuleVersion: worst.RuleVersion, Confidence: worst.Confidence},
	})
}

// displayLabel is the best name this event carries for the user who sent
// it. message-analyzer/dispatcher never look a display name up (that costs
// a Telegram round trip on every message), so the username is the only one
// available here; the numeric id is the honest fallback and is what these
// notices showed before they had a name slot at all.
func displayLabel(event TextEvent) string {
	if n := strings.TrimSpace(event.FirstName); n != "" {
		return n
	}
	if u := strings.TrimSpace(event.Username); u != "" {
		return "@" + u
	}
	return strconv.FormatInt(event.UserID, 10)
}

// actionsFromPolicy builds the ActionRequest(s) an enabled PolicySpec
// drives — Delete is independent of Action (plan 019: a mute policy can
// also delete the triggering message), matching the existing severity-2
// path's own dual-action shape.
func actionsFromPolicy(event TextEvent, worst Violation, spec PolicySpec, reason string) []ActionRequest {
	var actions []ActionRequest
	actionType, hasAction := spec.Action.ToActionType()
	// PolicyActionDeleteOnly's ActionType IS ActionDelete (see
	// PolicyAction.ToActionType's own doc comment) — lockmode.go's real
	// production shape sets Delete=true alongside Action for every mode,
	// including delete_only, so without this check both branches below
	// would each append their own identical ActionDelete, publishing the
	// same delete twice for every hit of any lock in plain "delete" mode.
	// Found 2026-08-28 (live report, "قفل فورارد کار نمیکنه" — the
	// forward-lock report itself turned out to be an unrelated
	// VIP-exemption test artifact, but this duplicate was real and
	// present for every lock, not just forward).
	deleteAlreadyCoveredByAction := spec.Delete && hasAction && actionType == ActionDelete
	if spec.Delete {
		actions = append(actions, ActionRequest{
			GroupID: event.ChatID, UserID: event.UserID, AuthorID: event.UserID, MessageID: event.MessageID,
			Action: ActionDelete, Reason: reason, RuleName: worst.Rule, RuleVersion: worst.RuleVersion, Confidence: worst.Confidence,
		})
	}
	if hasAction && !deleteAlreadyCoveredByAction {
		// Deliberately group-scoped, even for PolicyActionBan — the
		// existing severity-3 fallback's ActionGlobalBan (ban across every
		// group this bot serves) is a distinct, more drastic action Plan
		// 019's own enum doesn't separately name; a per-feature policy's
		// "ban" means "ban in this group," not "ban everywhere."
		actions = append(actions, ActionRequest{
			GroupID: event.ChatID, UserID: event.UserID, AuthorID: event.UserID, MessageID: event.MessageID,
			Action: actionType, Reason: reason, Duration: int(spec.Duration),
			RuleName: worst.Rule, RuleVersion: worst.RuleVersion, Confidence: worst.Confidence,
		})
	}
	return actions
}

// appendAutoNotice adds one user-facing chat message to an automated
// (Rule Engine / structural-lock) action set, but only when that set
// contains something beyond a plain delete — added 2026-08-18 at explicit
// user request: silently deleting a locked message (e.g. a link) needs no
// explanation, but muting/warning/banning someone does. Never exposes the
// internal rule name/detail (that stays in Reason, for the audit log
// only) — just plain language describing what happened. A manual admin
// command (e.g. /ban) never reaches this function at all; it already
// builds its own confirmation text in command-handler.
//
// The notice is sent as an **ephemeral message** — Telegram's "only
// visible to you", Bot API 10.2's receiver_user_id (2026-08-21 user
// request). Only the offender sees it; the rest of the group sees the
// offending message simply disappear. This is the right default for an
// automated notice: it is feedback owed to one person, not an
// announcement, and it removes the pile-up of bot scolding that a busy
// group otherwise accumulates. Nothing depends on it arriving — see
// ActionRequest.Ephemeral for why that matters.
//
// Setting UserID/ReceiverUserID also fixes a real pre-existing bug: the
// notice used to carry no user identity at all, so action-worker's
// botMessageFingerprint (GroupID + UserID + text + ReceiverUserID + …)
// hashed identically for every offender. Two users tripping the same
// lock inside the group's dedup window collapsed to one claim, and the
// second user's notice was silently dropped as a duplicate.
// who is the offender's display label for the notice's %[2]s slot,
// falling back to their numeric id when no name is known — which renders
// exactly what these templates used to show before they gained a name
// argument, so the fallback is a real fallback and not a placeholder.
func appendAutoNotice(lang locale.Lang, chatID int64, who string, actions []ActionRequest) []ActionRequest {
	for _, a := range actions {
		var text string
		switch a.Action {
		case ActionWarn:
			// Deliberately no notice here. An automated warn's user-facing
			// text has to state where the user now stands ("2/3"), and that
			// count only exists after action-worker records the warn — so
			// action-worker sends it (applyAutomatedWarn). Emitting one here
			// too would double-message the offender, and the one from here
			// would be the less informative of the two.
			continue
		case ActionMute:
			text = locale.T(lang, "auto.action_mute", locale.Mention(a.UserID, who), humanizeSecondsForNotice(lang, a.Duration))
		case ActionKick:
			text = locale.T(lang, "auto.action_kick", locale.Mention(a.UserID, who))
		case ActionBan, ActionGlobalBan:
			text = locale.T(lang, "auto.action_ban", locale.Mention(a.UserID, who))
		default:
			continue
		}
		return append(actions, ActionRequest{
			GroupID: chatID, UserID: a.UserID, Action: ActionSendMessage, Reason: text,
			Ephemeral: true, ReceiverUserID: a.UserID,
		})
	}
	return actions
}

// humanizeSecondsForNotice is a minimal fa/en duration phrase for
// appendAutoNotice's mute notice — deliberately not shared with
// command-handler's own humanDurationFa/En (that package already imports
// shared/models, so the reverse import would cycle); same small-per-
// package-duplicate precedent as permissionsForChatAdmin's own doc
// comment elsewhere in this codebase.
func humanizeSecondsForNotice(lang locale.Lang, seconds int) string {
	hours := seconds / 3600
	if lang == locale.En {
		if hours <= 1 {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", hours)
	}
	if hours <= 1 {
		return "۱ ساعت"
	}
	return fmt.Sprintf("%d ساعت", hours)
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

// GroupMemberSeenEvent (plan 091 phase 3 item 4) carries exactly
// UpsertGroupMemberBatch's own parameters — one (group, user) sighting,
// published on SubjectGroupMemberSeen by dispatcher's recordGroupMember in
// place of the synchronous Postgres call it used to make inline on the
// message-routing hot path. GroupTitle/GroupUsername/Username/FirstName/
// LastName are frequently empty (Telegram doesn't always send them, and a
// join-event sighting may only have partial data) — `omitempty` here
// mirrors UpsertGroupMemberBatch's own COALESCE(NULLIF(...)) SQL, which
// already treats an empty string as "no new value, keep what's stored".
type GroupMemberSeenEvent struct {
	Envelope      EventEnvelope `json:"envelope"`
	GroupID       int64         `json:"group_id"`
	GroupTitle    string        `json:"group_title,omitempty"`
	GroupUsername string        `json:"group_username,omitempty"`
	UserID        int64         `json:"user_id"`
	Username      string        `json:"username,omitempty"`
	FirstName     string        `json:"first_name,omitempty"`
	LastName      string        `json:"last_name,omitempty"`
	IsBot         bool          `json:"is_bot,omitempty"`
}

// ViolationEvidenceRecordedEvent (Lever 2 batching, this task's own "Bucket
// C — write-only telemetry" follow-up to plan 091 phase 3 item 4) carries
// exactly mongostore.ViolationEvidenceDoc's own fields — one violation
// document, published by BOTH message-analyzer's archiveViolations and
// nsfw-scanner's takeAction/handleProfile in place of the synchronous
// mongo.SaveViolationEvidence call each used to make inline. Both services
// publish to the SAME SubjectViolationEvidenceRecorded below: a single
// dedicated NATS pull consumer, hosted in message-analyzer (see
// services/message-analyzer/msganalyzer/violationevidencebatch.go) because
// it is one of the two publishers and already owns the Mongo wiring this
// needs, accumulates events from both producers and writes them as one
// Mongo InsertMany call via mongostore.SaveViolationEvidenceBatch. A
// repo-wide audit (this task's own starting point) confirmed no read path
// anywhere consumes violation_evidence today — Review Queue reads Postgres
// only (pgstore.ReviewQueueEntry) — so this is genuinely write-only
// telemetry, safe to delay/batch. mongostore does not import shared/models
// (no reverse dependency, same convention as pgstore.GroupMemberSighting),
// so this is intentionally its own duplicate of ViolationEvidenceDoc's
// shape rather than a shared type.
type ViolationEvidenceRecordedEvent struct {
	Envelope      EventEnvelope `json:"envelope"`
	GroupID       int64         `json:"group_id"`
	UserID        int64         `json:"user_id"`
	ViolationType string        `json:"violation_type"`
	Severity      int           `json:"severity,omitempty"`
	Detail        string        `json:"detail,omitempty"`
	Confidence    *float64      `json:"confidence,omitempty"`
	SourceService string        `json:"source_service"`
	RefMessageID  int64         `json:"ref_message_id,omitempty"`
	// NormalizerVersion — see mongostore.ViolationEvidenceDoc's own field of
	// the same name for what this records and why it's sometimes empty.
	NormalizerVersion string `json:"normalizer_version,omitempty"`
}

// ModerationEvidenceRecordedEvent (Lever 2 batching) carries exactly
// pgstore.ModerationEvidence's own fields — one manual admin moderation
// decision snapshot, published by command-handler's recordModerationEvidence
// (the sole caller of pgstore.RecordModerationEvidence anywhere in this
// repo) in place of the synchronous Postgres INSERT it used to make inline.
// A dedicated NATS pull consumer, hosted in command-handler itself (see
// services/command-handler/cmdhandler/moderationevidencebatch.go — the
// natural home since command-handler is this event's only publisher and
// already owns the pgstore wiring this needs), accumulates these across
// possibly many admin actions and writes them as one Postgres transaction
// via pgstore.RecordModerationEvidenceBatch, mirroring
// UpsertGroupMemberBatchMulti's per-row SAVEPOINT shape. Features is kept as
// raw JSON (matching pgstore.ModerationEvidence.Features's own
// json.RawMessage convention) rather than re-parsed/re-typed here.
type ModerationEvidenceRecordedEvent struct {
	Envelope  EventEnvelope   `json:"envelope"`
	GroupID   int64           `json:"group_id"`
	UserID    int64           `json:"user_id"`
	AdminID   int64           `json:"admin_id"`
	Action    string          `json:"action"`
	BotMissed bool            `json:"bot_missed"`
	Features  json.RawMessage `json:"features,omitempty"`
}

// MessageReceiptRecordedEvent (Lever 2 batching) carries exactly
// pgstore.TelegramMessageReceipt's own parameters (plus the group's
// deadlineAfter duration CreateMessageReceipt separately takes as an
// argument — see DeadlineAfterSecs below) — one successful bot send worth
// recording, published by action-worker's recordMessageReceipt (the sole
// caller of pgstore.CreateMessageReceipt anywhere in this repo) in place of
// the synchronous Postgres transaction it used to run inline. A dedicated
// NATS pull consumer, hosted in action-worker itself (see
// services/action-worker/actionworker/messagereceiptbatch.go — action-worker
// is this event's only publisher and already owns the pgstore wiring this
// needs), accumulates these across possibly many sends and writes them as
// one Postgres transaction via pgstore.CreateMessageReceiptBatch, mirroring
// UpsertGroupMemberBatchMulti's per-row SAVEPOINT shape. DeleteDueAtUnix is
// 0 when the send resolved to a policy with no eventual deletion (e.g.
// LifetimeKeep) — mirrors TelegramMessageReceipt.DeleteDueAt's own
// nil-means-none convention without needing a pointer in a JSON event.
type MessageReceiptRecordedEvent struct {
	Envelope        EventEnvelope `json:"envelope"`
	ActionID        string        `json:"action_id"`
	ChatID          int64         `json:"chat_id"`
	MessageID       int64         `json:"message_id"`
	SenderBotID     int64         `json:"sender_bot_id"`
	Surface         string        `json:"surface"`
	SentAtUnix      int64         `json:"sent_at_unix"`
	LifetimeMode    string        `json:"lifetime_mode"`
	DeleteDueAtUnix int64         `json:"delete_due_at_unix,omitempty"`
	ThreadID        int64         `json:"thread_id,omitempty"`
	// DeadlineAfterSecs is the deadlineAfter duration (in seconds) the
	// producer's own w.messageCleanupDeadlineAfter config was set to at
	// publish time — carried explicitly rather than re-read from the
	// consumer's own config, since a rolling deploy could otherwise apply a
	// newer/older instance's config value to an older/newer event.
	DeadlineAfterSecs int64 `json:"deadline_after_secs"`
}

// NATS subjects — single source of truth
const (
	// SubjectRaw is the wildcard used for stream capture and for the
	// dispatcher's consumer filter — it matches every bot's raw updates.
	SubjectRaw = "telegram.updates.raw.*"
	// SubjectRawFmt builds the concrete per-bot publish subject:
	// fmt.Sprintf(SubjectRawFmt, botLabel), e.g. "telegram.updates.raw.bot1".
	SubjectRawFmt  = "telegram.updates.raw.%s"
	SubjectText    = "events.message.text"
	SubjectCommand = "events.message.command"
	SubjectMedia   = "events.message.media"
	// SubjectMediaFilter is a separate copy of normalized media metadata
	// for exact file_unique_id moderation. It must not overlap SubjectMedia:
	// the TELEGRAM stream uses WorkQueuePolicy and nsfw-scanner already owns
	// the SubjectMedia consumer.
	SubjectMediaFilter     = "events.message.media_filter"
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

	// SubjectGroupMemberSeen carries GroupMemberSeenEvent (plan 091 phase 3
	// item 4 — "Lever 2" true cross-message batching). dispatcher's
	// recordGroupMember used to call shared/pgstore.UpsertGroupMemberBatch
	// synchronously, inline, on the message-routing hot path, once per
	// (group, user) pair per groupMemberSeenTTL window; it now just
	// publishes this event (still gated by the same TryClaimGroupMemberSeen
	// throttle) and returns immediately. A dedicated pull consumer
	// (services/dispatcher/dispatcher/groupmemberbatch.go) accumulates up
	// to N of these (or waits up to T, whichever comes first) and writes
	// them as one Postgres transaction via
	// pgstore.UpsertGroupMemberBatchMulti — the actual "10 requests/sec
	// collapse into 1" batching this event exists for. Fits inside
	// natsclient.BootstrapStream's existing "events.>" wildcard, no stream
	// config change needed.
	SubjectGroupMemberSeen = "events.group.member_seen"

	// SubjectViolationEvidenceRecorded/SubjectModerationEvidenceRecorded/
	// SubjectMessageReceiptRecorded (Lever 2 batching, Bucket C write-only
	// telemetry) carry ViolationEvidenceRecordedEvent/
	// ModerationEvidenceRecordedEvent/MessageReceiptRecordedEvent
	// respectively — see each event type's own doc comment above for its
	// producer(s), consumer, and the batch-write method it drives. All
	// three fit inside natsclient.BootstrapStream's existing "events.>"
	// wildcard, no stream config change needed.
	SubjectViolationEvidenceRecorded  = "events.evidence.violation_recorded"
	SubjectModerationEvidenceRecorded = "events.evidence.moderation_recorded"
	SubjectMessageReceiptRecorded     = "events.receipt.message_recorded"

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

// TaskTypeVIPExpire (plan 089 Phase 2 continued, 2026-08-16, تنظیم ویژه X Y
// — DigiAnti's own time-limited VIP grant): scheduled by command-handler's
// /addvip when a duration is given, handled by action-worker since that's
// the pattern every other cross-service task type here already follows
// (same reasoning as TaskTypeCaptchaTimeout above) — action-worker itself
// has no special reason to hold groupsettings.Store over command-handler,
// but consistency with the established split matters more than which
// specific service happens to own the timer.
const TaskTypeVIPExpire = "vip_expire"

type VIPExpireTask struct {
	GroupID int64 `json:"group_id"`
	UserID  int64 `json:"user_id"`
}

// TaskTypePanelTimeout is scheduled once after the initial panel send and
// again on every interaction. Action-worker deletes the panel only when the
// sliding Redis activity flag has expired. Text remains for backward wire
// compatibility with already-scheduled tasks and is no longer displayed.
const TaskTypePanelTimeout = "panel_timeout"

const DefaultPanelIdleSeconds = 5 * 60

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
	GroupID    int64  `json:"group_id"`
	ShouldLock bool   `json:"should_lock"`
	StartHour  int    `json:"start_hour"`
	EndHour    int    `json:"end_hour"`
	Timezone   string `json:"timezone"`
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

// TaskTypeGroupCleanup — پاکسازی گروه (2026-09-03), a self-rescheduling
// per-slot task exactly like TaskTypeNightModeCheck above: scheduled by
// command-handler (paneladvgroupcleanup.go) the moment a slot is added or
// its hour changed, then by action-worker itself for every subsequent
// daily occurrence of that same hour. Hour/Timezone are the schedule
// revision this task was created for — action-worker's own handler
// re-checks these against the group's CURRENT settings before doing
// anything (groupCleanupTaskMatchesSettings), so a slot that was removed
// or moved to a different hour since this was scheduled simply stops the
// chain here rather than firing against stale configuration.
const TaskTypeGroupCleanup = "group_cleanup"

type GroupCleanupTask struct {
	GroupID  int64  `json:"group_id"`
	Hour     int    `json:"hour"`
	Timezone string `json:"timezone"`
}

// NextDailyHourOccurrence returns the next wall-clock time (in tz) that
// hour (0-23) occurs after now — today if that hour hasn't passed yet
// today, tomorrow otherwise. Uses time.Date against a named time.Location
// so DST transitions are handled by the standard library, the same
// approach NextNightModeTransition above already takes for the identical
// reason. An invalid/unknown tz falls back to UTC rather than erroring —
// callers (action-worker's resolveTimezone) already default empty/unknown
// timezones to "UTC" before this is ever called, so this is a second,
// harmless line of defense, not the primary handling.
func NextDailyHourOccurrence(now time.Time, hour int, tz string) time.Time {
	loc, err := time.LoadLocation(tz)
	if err != nil || loc == nil {
		loc = time.UTC
	}
	local := now.In(loc)
	todayAt := time.Date(local.Year(), local.Month(), local.Day(), hour, 0, 0, 0, loc)
	if !local.Before(todayAt) {
		return todayAt.Add(24 * time.Hour)
	}
	return todayAt
}
