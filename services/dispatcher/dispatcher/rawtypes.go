package dispatcher

import (
	"encoding/json"
)

type rawTelegramUpdate struct {
	UpdateID          int64               `json:"update_id"`
	Message           *rawMessage         `json:"message"`
	EditedMessage     *rawMessage         `json:"edited_message"`
	CallbackQuery     *rawCallbackQuery   `json:"callback_query"`
	MyChatMember      *rawChatMember      `json:"my_chat_member"`
	ChatMember        *rawChatMember      `json:"chat_member"`
	ChannelPost       *rawMessage         `json:"channel_post"`
	EditedChannelPost *rawMessage         `json:"edited_channel_post"`
	ChatJoinRequest   *rawChatJoinRequest `json:"chat_join_request"`
	// MessageReaction/MessageReactionCount (Plan 011 §6.2) only ever arrive
	// when the receiving bot both requested them via allowed_updates (opt-in,
	// same GATEWAY_ALLOWED_UPDATES mechanism plan 028 built — not part of
	// defaultAllowedUpdates) and is a group admin (Telegram's own
	// precondition for either update type).
	MessageReaction      *rawMessageReaction      `json:"message_reaction"`
	MessageReactionCount *rawMessageReactionCount `json:"message_reaction_count"`
}

// rawReactionType is Telegram's ReactionType tagged union — verified
// against GramIO + aiogram before coding (see
// plans/042-message-reaction-events.md): {"type":"emoji","emoji":"..."} |
// {"type":"custom_emoji","custom_emoji_id":"..."} | {"type":"paid"}.
type rawReactionType struct {
	Type          string `json:"type"`
	Emoji         string `json:"emoji,omitempty"`
	CustomEmojiID string `json:"custom_emoji_id,omitempty"`
}

// reactionKind maps a rawReactionType to MessageReactionEvent's allowlisted
// string form — a standard emoji's own literal value (Telegram's own
// bounded set), or a fixed category label for the two non-emoji variants,
// never the unbounded custom_emoji_id itself.
func reactionKind(rt rawReactionType) string {
	switch rt.Type {
	case "emoji":
		return rt.Emoji
	case "custom_emoji":
		return "custom_emoji"
	case "paid":
		return "paid"
	}
	return "unknown"
}

// rawMessageReaction is MessageReactionUpdated (non-anonymous reactions) —
// exactly the fields §6.2 needs; ActorChat is present instead of User when
// the reaction was made anonymously as a channel identity.
type rawMessageReaction struct {
	Chat        rawChat           `json:"chat"`
	MessageID   int64             `json:"message_id"`
	User        *rawUser          `json:"user,omitempty"`
	ActorChat   *rawChat          `json:"actor_chat,omitempty"`
	Date        int64             `json:"date"`
	OldReaction []rawReactionType `json:"old_reaction"`
	NewReaction []rawReactionType `json:"new_reaction"`
}

// rawReactionCount is one ReactionCount entry inside rawMessageReactionCount.
type rawReactionCount struct {
	Type       rawReactionType `json:"type"`
	TotalCount int             `json:"total_count"`
}

// rawMessageReactionCount is MessageReactionCountUpdated (anonymous
// reactions — no per-reactor identity exists to carry).
type rawMessageReactionCount struct {
	Chat      rawChat            `json:"chat"`
	MessageID int64              `json:"message_id"`
	Date      int64              `json:"date"`
	Reactions []rawReactionCount `json:"reactions"`
}

type rawChatJoinRequest struct {
	Chat struct {
		ID int64 `json:"id"`
	} `json:"chat"`
	From struct {
		ID int64 `json:"id"`
	} `json:"from"`
	Date int64 `json:"date"`
}

type rawMessage struct {
	MessageID int64    `json:"message_id"`
	From      *rawUser `json:"from"`
	Chat      rawChat  `json:"chat"`
	Date      int64    `json:"date"`
	// MessageThreadID (2026-08-18, explicit user request): present only in
	// a forum-mode group's named topic (never the default "General"
	// topic) — dispatcher didn't parse this at all before per-topic lock
	// overrides (see groupsettings.Settings.TopicOverrides). Zero means
	// "not in a named topic," matching Telegram's own omission convention
	// (the field is simply absent from a non-forum/General-topic message).
	MessageThreadID int64             `json:"message_thread_id,omitempty"`
	Text            string            `json:"text"`
	Caption         string            `json:"caption"`
	Photo           []json.RawMessage `json:"photo"`
	Video           *json.RawMessage  `json:"video"`
	Document        *json.RawMessage  `json:"document"`
	Sticker         *json.RawMessage  `json:"sticker"`
	Animation       *json.RawMessage  `json:"animation"`
	Voice           *json.RawMessage  `json:"voice"`
	Audio           *json.RawMessage  `json:"audio"`
	VideoNote       *json.RawMessage  `json:"video_note"`
	Poll            *json.RawMessage  `json:"poll"`
	Contact         *json.RawMessage  `json:"contact"`
	Location        *json.RawMessage  `json:"location"`
	// Plan 017 Phase E / plan 031: none of these 9 fields carry a file_id
	// — same structural-check-only shape as Poll/Contact/Location above,
	// no media/NSFW pipeline involvement. Giveaway/Checklist are each one
	// logical content type spread across multiple JSON keys (a scheduled
	// giveaway message vs. its own service-message variants; a checklist
	// message vs. its own task-update service messages) — see
	// routeMessage's own giveaway/checklist checks for the combined OR.
	Dice                *json.RawMessage `json:"dice"`
	Venue               *json.RawMessage `json:"venue"`
	Game                *json.RawMessage `json:"game"`
	Story               *json.RawMessage `json:"story"`
	Giveaway            *json.RawMessage `json:"giveaway"`
	GiveawayCreated     *json.RawMessage `json:"giveaway_created"`
	GiveawayWinners     *json.RawMessage `json:"giveaway_winners"`
	GiveawayCompleted   *json.RawMessage `json:"giveaway_completed"`
	Checklist           *json.RawMessage `json:"checklist"`
	ChecklistTasksDone  *json.RawMessage `json:"checklist_tasks_done"`
	ChecklistTasksAdded *json.RawMessage `json:"checklist_tasks_added"`
	NewChatMembers      []rawUser        `json:"new_chat_members"`
	LeftChatMember      *rawUser         `json:"left_chat_member"`
	PinnedMessage       *json.RawMessage `json:"pinned_message"`
	// VideoChat* (2026-08-18, BlockVideoChat / DigiAnti's "حذف پیام‌های
	// ویدیو چت"): four distinct service-message fields, any one of which
	// marks this message as a video-chat notification — none carry a
	// file_id, structural check only, same shape as PinnedMessage above.
	VideoChatStarted             *json.RawMessage `json:"video_chat_started,omitempty"`
	VideoChatEnded               *json.RawMessage `json:"video_chat_ended,omitempty"`
	VideoChatScheduled           *json.RawMessage `json:"video_chat_scheduled,omitempty"`
	VideoChatParticipantsInvited *json.RawMessage `json:"video_chat_participants_invited,omitempty"`
	// Community* (2026-08-21, Bot API 10.2): service messages marking this
	// chat joining or leaving a Community. community_chat_removed is
	// documented as "currently holds no information" — an empty object,
	// which is exactly why both are *json.RawMessage presence checks and
	// neither is ever decoded.
	CommunityChatAdded   *json.RawMessage `json:"community_chat_added,omitempty"`
	CommunityChatRemoved *json.RawMessage `json:"community_chat_removed,omitempty"`
	Entities             []rawEntity      `json:"entities"`
	// CaptionEntities mirrors Entities but for a media message's caption —
	// backs the entity-type content locks (numbers/code/bold/italic, plan
	// 089 Phase 2) on captioned media, not just plain text.
	CaptionEntities []rawEntity `json:"caption_entities,omitempty"`
	// SenderChat (Bot API 5.0+) is present instead of/alongside From when a
	// message is sent "as the group" via Telegram's anonymous-admin
	// feature — backs BlockAnonymousAdmin (plan 089 Phase 2). Only ID is
	// ever read.
	SenderChat *rawChat `json:"sender_chat,omitempty"`
	// ReplyToMessage is deliberately a minimal, non-recursive struct (plan
	// 012 §12 Phase C item 1), not *rawMessage — Telegram's own
	// reply_to_message can itself carry a reply_to_message, and so on; a
	// fully recursive *rawMessage here would let a deeply nested reply
	// chain (crafted, or from a misbehaving self-hosted Bot API server)
	// cost unbounded parse time/memory with no depth limit. Only the five
	// fields actually read anywhere in this package (see the
	// m.ReplyToMessage.* call sites below) are kept.
	ReplyToMessage *rawReplyMessage `json:"reply_to_message"`
	// Forward detection: ForwardDate is the legacy Bot API field; ForwardOrigin
	// is the field Telegram replaced it with (Bot API 7.0+, Aug 2023). Check
	// both since either may be present depending on client/server version.
	ForwardDate   int64            `json:"forward_date,omitempty"`
	ForwardOrigin *json.RawMessage `json:"forward_origin,omitempty"`
	// ViaBot is present when the message was sent through an inline bot
	// (e.g. typing "@somebot query" and picking a result).
	ViaBot *rawUser `json:"via_bot,omitempty"`
	// HasMediaSpoiler (Bot API 7.0+) is true when the sender marked a
	// photo/video/animation as a spoiler — backs BlockSpoiler (plan 089
	// Phase 1).
	HasMediaSpoiler bool `json:"has_media_spoiler,omitempty"`
	// ExternalReply (Bot API 7.0+) is present when this message quotes a
	// message from a *different* chat (e.g. a linked channel) rather than a
	// reply_to_message within this same chat — backs BlockExternalReply
	// (plan 089 Phase 1). Presence-only check, same shape as Dice/Venue/etc.
	// above — no field inside it is ever read.
	ExternalReply *json.RawMessage `json:"external_reply,omitempty"`
}

// rawReplyMessage is rawMessage.ReplyToMessage's type — see that field's
// own doc comment for why this is deliberately not *rawMessage. Exactly
// the fields read at the m.ReplyToMessage.* call sites in this package,
// nothing more; widen it only alongside a new such call site.
type rawReplyMessage struct {
	MessageID int64             `json:"message_id"`
	From      *rawUser          `json:"from"`
	Text      string            `json:"text"`
	Caption   string            `json:"caption"`
	Photo     []json.RawMessage `json:"photo"`
	Video     *json.RawMessage  `json:"video"`
	Document  *json.RawMessage  `json:"document"`
	Sticker   *json.RawMessage  `json:"sticker"`
	Animation *json.RawMessage  `json:"animation"`
	Voice     *json.RawMessage  `json:"voice"`
	Audio     *json.RawMessage  `json:"audio"`
	VideoNote *json.RawMessage  `json:"video_note"`
}

func (m *rawMessage) isForwarded() bool {
	return m.ForwardDate != 0 || m.ForwardOrigin != nil
}

func (m *rawMessage) isInlineBot() bool {
	return m.ViaBot != nil
}

// telegramAnonymousAdminUserID is Telegram's fixed, publicly documented
// pseudo-user id ("GroupAnonymousBot") stamped onto From.ID whenever a
// group admin with the "remain anonymous" right sends a message "as the
// group" — never a real member's own id, so any permission check comparing
// against it directly always fails for a genuine anonymous admin. See
// isAnonymousAdminSender below, which is the fix for that.
const telegramAnonymousAdminUserID = 1087968824

// isAnonymousAdminSender reports whether this message was sent "as the
// group" via Telegram's anonymous-admin feature — the same underlying
// signal BlockAnonymousAdmin (routeMessage's own m.SenderChat != nil check,
// ~line 298) already uses for a deliberate, separate content-lock feature,
// but here used for the opposite purpose: recognizing the sender as a
// group admin for permission checks, rather than blocking the post.
//
// SenderChat.ID == Chat.ID is the primary signal — it means "this message
// was sent as THIS group itself," as opposed to sender_chat being present
// for some other reason (e.g. a linked channel's discussion-group forward,
// where sender_chat would be the channel, not the group). From.ID's fixed
// pseudo-value is checked too, belt-and-suspenders, since Telegram always
// sets it for this case but the two signals are independent in the Bot API
// docs and only SenderChat is otherwise read anywhere in this package.
func (m *rawMessage) isAnonymousAdminSender() bool {
	if m == nil || m.SenderChat == nil {
		return false
	}
	if m.SenderChat.ID == m.Chat.ID {
		return true
	}
	return m.From != nil && m.From.ID == telegramAnonymousAdminUserID
}

type rawUser struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
	// LanguageCode (Plan 013 §8.1's future locale resolver input) is the
	// sender's Telegram client language, an IETF BCP 47 tag — optional,
	// empty when Telegram doesn't report it. Carried through only to
	// CommandEvent/PanelCallbackEvent for now (plan 044's own scope);
	// BCP 47 normalization/fallback-chain resolution is a separate,
	// larger future phase, not implemented here.
	LanguageCode string `json:"language_code,omitempty"`
}

type rawChat struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"` // private, group, supergroup, channel
	Title    string `json:"title"`
	Username string `json:"username"`
}

type rawEntity struct {
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
	URL    string `json:"url,omitempty"`
}

type rawCallbackQuery struct {
	ID      string      `json:"id"`
	From    rawUser     `json:"from"`
	Message *rawMessage `json:"message"`
	Data    string      `json:"data"`
}

type rawChatMember struct {
	Chat          rawChat `json:"chat"`
	From          rawUser `json:"from"`
	Date          int64   `json:"date"`
	OldChatMember struct {
		Status string  `json:"status"`
		User   rawUser `json:"user"`
	} `json:"old_chat_member"`
	NewChatMember struct {
		Status string  `json:"status"`
		User   rawUser `json:"user"`
		// The 6 group-relevant boolean rights Telegram's
		// ChatMemberAdministrator object carries (verified against the
		// current Bot API docs, not guessed) — present only when Status is
		// "administrator" (zero-value/absent for every other status,
		// including "creator", which carries no individual rights fields
		// at all since a creator implicitly has everything). Plan 074's
		// fix: previously parsed nowhere at all, so every real admin
		// promotion silently fell back to a hardcoded Ban+Mute+Delete
		// default regardless of what Telegram actually granted them.
		CanDeleteMessages  bool `json:"can_delete_messages,omitempty"`
		CanRestrictMembers bool `json:"can_restrict_members,omitempty"`
		CanPromoteMembers  bool `json:"can_promote_members,omitempty"`
		CanChangeInfo      bool `json:"can_change_info,omitempty"`
		CanPinMessages     bool `json:"can_pin_messages,omitempty"`
		CanManageChat      bool `json:"can_manage_chat,omitempty"`
	} `json:"new_chat_member"`
	// InviteLink is present only when Telegram knows the join came through
	// a specific invite link (prog.md §34) — nil for joins via "Add
	// Members", a public username link, or when the bot lacks visibility.
	InviteLink *struct {
		InviteLink string  `json:"invite_link"`
		Creator    rawUser `json:"creator"`
	} `json:"invite_link,omitempty"`
}
