// Package groupsettings is the Group Snapshot coordinator: MongoDB
// (shared/mongostore) is the durable source of truth for per-group settings
// and admin permissions, Redis (shared/redisstore) caches the merged result
// with a sliding TTL that refreshes on every read — an active group stays
// cached, a quiet one falls back to Mongo. Every read and write goes through
// this package; nothing else should touch the underlying Mongo collections
// directly.
package groupsettings

import (
	"slices"
	"time"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// Permission bits — internal representation only. Callers use the named
// capability methods (CanBan, CanMute, ...) on Store, never a bare bitmask
// check, per the project's "no generic is_admin check" requirement.
//
// prog.md §23 lists 16 named capabilities; CanBan/CanUnban share PermBan and
// CanMute/CanUnmute share PermMute (the un-variant is always the inverse of
// the same underlying right, not a separate grant) — so the 16 named
// capabilities map onto these 14 bits.
const (
	PermBan    = 1
	PermMute   = 2
	PermDelete = 4
	PermWarn   = 8
	PermConfig = 16 // CanManageSettings

	PermManageLocks       = 32   // CanManageLocks
	PermManageAdmins      = 64   // CanManageAdmins
	PermManageWelcome     = 128  // CanManageWelcome
	PermPin               = 256  // CanPin
	PermManageRules       = 512  // CanManageRules
	PermViewAudit         = 1024 // CanViewAudit
	PermEmergencyMode     = 2048 // CanUseEmergencyMode
	PermManageGlobalLists = 4096 // CanManageGlobalLists
	PermRestoreConfig     = 8192 // CanRestoreConfiguration
	// PermManageGroupIntelligence gates read access to Plan 011's local
	// group-intelligence profile (aggregate volume/media-mix/activity
	// stats, no raw message content) — decided but never actually landed
	// in code (child plan 039, 2026-08-07); added now as this
	// permission's first real consumer (child plan 073's admin command).
	// Deliberately its own bit, not a reuse of PermConfig/PermViewAudit —
	// "can see this group's own aggregate behavior stats" is a narrower,
	// separate grant from either "can change settings" or "can see the
	// moderation audit log."
	PermManageGroupIntelligence = 16384 // CanManageGroupIntelligence
)

// Settings is a group's full durable configuration. Defaults are defined by
// defaultSettings and persisted by /setup; runtime services never consult ENV
// for these group policies. Pointer fields retain "unset" only where the
// domain needs a third state. This struct's JSON tags are the exact shape
// cached in Redis — no separate serialization layer.
type Settings struct {
	AntiSpamEnabled   bool `json:"anti_spam_enabled"`
	NSFWEnabled       bool `json:"nsfw_scan_enabled"`
	CrossGroupEnabled bool `json:"cross_group_enabled"`
	FloodMaxMsgs      *int `json:"flood_max_msgs,omitempty"`
	FloodWindowSecs   *int `json:"flood_window_secs,omitempty"`
	MaxLinksAllowed   *int `json:"max_links_allowed,omitempty"`
	WarnLimit         int  `json:"warn_limit"`
	// WarnLimitAction is what happens when a user reaches WarnLimit
	// (2026-08-22 user request: "کاربر نیازی نیست بن بشه و این اصلا نباید
	// اتفاق بیفته مگر خود ادمین‌ها تنظیم بن بهش بدن").
	//
	// Defaults to mute. An automatic ban is a decision only a group's own
	// admins should be able to make, so it is never the fallback — reaching
	// a warn limit is evidence of nuisance, not of an account that must be
	// removed, and a wrong ban costs far more than a wrong mute.
	WarnLimitAction models.PolicyAction `json:"warn_limit_action,omitempty"`
	// WarnLimitDuration is how long WarnLimitAction restricts for, in
	// seconds, when the action is a timed one (mute). Zero means the
	// package default.
	WarnLimitDuration int64 `json:"warn_limit_duration,omitempty"`

	BlockForwarded     bool `json:"block_forwarded"`
	MaxHashtagsAllowed *int `json:"max_hashtags_allowed,omitempty"`
	BlockInlineBots    bool `json:"block_inline_bots"`
	AutoDeleteSecs     *int `json:"auto_delete_secs,omitempty"`
	// BotMessageDedupSecs suppresses identical bot-authored output in one
	// group for this many seconds. CommandCleanupSecs delays removal of an
	// allowed command invocation. Both are durable per-group settings; zero
	// disables the respective behavior.
	BotMessageDedupSecs int `json:"bot_message_dedup_secs"`
	CommandCleanupSecs  int `json:"command_cleanup_secs"`

	// The remaining fields are /setup's named "locks" (prog.md's DigiAnti-
	// style install message) — each backs a real enforcement path, not just
	// the confirmation text.
	BlockFiles           bool `json:"block_files"`            // قفل فایل: delete document/file messages
	BlockTelegramService bool `json:"block_telegram_service"` // قفل سرویس تلگرام: delete pin/service notifications
	BlockUnknownBots     bool `json:"block_unknown_bots"`     // قفل ورود ربات: kick non-whitelisted bots added to the group
	BlockBotAdder        bool `json:"block_bot_adder"`        // قفل اد کننده ربات: punish whoever added an unknown bot
	BlockPublicCommands  bool `json:"block_public_commands"`  // قفل دستورات عمومی: utility commands (price/weather/...) admin-only
	WelcomeEnabled       bool `json:"welcome_enabled"`        // خوش‌آمدگویی: send a welcome message on join
	// BlockTabchi (قفل تبچی, 2026-08-18) is the ENFORCEMENT half of the
	// Tabchi detector — see db/migrations/024_tabchi.sql for what a
	// Tabchi is. Detection runs for every group unconditionally and is
	// pure observation; this flag is what lets a group act on the shared
	// result (ban a confirmed Tabchi on join, and on their next message).
	// Off by default everywhere, including /setup: banning someone on a
	// cross-group signal is exactly the behavior that produced false
	// positives before this system existed, so a group opts in.
	BlockTabchi bool `json:"block_tabchi,omitempty"`
	// ShareGlobalPatterns (2026-08-18) opts this group into prog.md
	// §32.8's Global Pattern Library. That section is explicit that the
	// capability "Must be: Opt-in, Privacy-aware", so this defaults to
	// false and nothing leaves the group without it. Even when enabled,
	// the only thing that ever crosses a group boundary is an anonymized
	// pattern string (today: a domain the group's own link lock already
	// acted on) plus a count — never a message, a user, or this group's
	// identity. See services/learning-worker.
	ShareGlobalPatterns bool `json:"share_global_patterns,omitempty"`
	// TabchiHoneypot (تله تبچی, 2026-08-18) marks this group as a trap.
	// Tabchi accounts harvest invite links and auto-join whatever they
	// find, so a group whose link is seeded purely as bait catches them
	// by their own behavior — the user's own idea: "بعضی وقتا میایم لینک
	// ی گروه رو میفرستیم که تله تبچی ها باشن چون تبچی ها میان لینک ها رو
	// باز میکنن و وارد میشن و اونجا میشه تشخیص داد".
	//
	// Joining a honeypot is strong evidence but never sufficient on its
	// own: it contributes no groups_hit (that only counts groups with
	// real ad evidence), and ScoreTabchi refuses any status at all below
	// MinGroups — so a trap join alone can never ban anyone, however
	// suspicious. Only turn this on for a group that exists solely as
	// bait; a real group with real members must never be one.
	TabchiHoneypot bool `json:"tabchi_honeypot,omitempty"`

	// ── Anti-Betrayal (ضد خیانت, plan 090) ──────────────────────────────────
	// A rogue/compromised admin mass-restricting members is a different
	// threat model from a Tabchi (see project memory
	// project_tabchi_detection.md) — this section is independent of and
	// does not replace that system.
	//
	// Real spec, captured live from a DigiAnti instance's own settings
	// screen (2026-08-31, plan 090): "In this section the owner can set a
	// threshold for restricting users. An admin who restricts more members
	// than the threshold gets demoted by the bot." Only one detection mode
	// was ever observed ("ساده"/Simple — count every Ban or Mute an admin
	// performs, together, toward one shared threshold); this is exactly
	// what's implemented here, with no speculative "advanced" mode.
	//
	// AntiBetrayalEnabled defaults to false (opt-in): unlike DigiAnti's own
	// observed default of ON, this is a brand-new capability being added to
	// existing groups that never asked for it — auto-demoting an admin is
	// consequential enough that a group's owner should turn it on
	// deliberately via the new command/panel section, not discover it
	// already active. AntiBetrayalWindowMinutes/AntiBetrayalMaxActions
	// match the observed defaults (10 minutes / 8 actions) exactly, applied
	// once AntiBetrayalEnabled is turned on.
	AntiBetrayalEnabled bool `json:"anti_betrayal_enabled,omitempty"`
	// AntiBetrayalWindowMinutes is the rolling window (see
	// redisstore.IncrAntiBetrayal's own doc comment for the sliding-window
	// algorithm) a group's Ban+Mute actions are counted over, per admin.
	// Zero is never a real stored value for an enabled group — defaultSettings
	// and the CurrentAppVersion 10 backfill both set this to
	// DefaultAntiBetrayalWindowMinutes; command-handler's own configuration
	// command also refuses to store zero (see antibetrayal.go).
	AntiBetrayalWindowMinutes int `json:"anti_betrayal_window_minutes,omitempty"`
	// AntiBetrayalMaxActions is how many Ban/Mute actions (combined, not
	// tracked separately — matching the observed "Ban یا سکوت" single
	// counter) an admin may perform within AntiBetrayalWindowMinutes before
	// the NEXT one over that limit auto-demotes them ("restricts MORE
	// members than the threshold" — the verbatim spec's own wording, hence
	// this is a strict `>`, not `>=`: the action that pushes the count to
	// exactly this value is still allowed, the one after that is not).
	AntiBetrayalMaxActions int `json:"anti_betrayal_max_actions,omitempty"`

	// Language selects which shared/locale catalog every reply to this
	// group is rendered in (prog.md §53's "Group language"). Empty string
	// (a group whose settings doc predates this field) behaves exactly
	// like "fa" — locale.T falls back to its default language for an
	// unrecognized value, so this never needs a migration.
	Language string `json:"language,omitempty"`

	// DryRunEnabled (prog.md §42): when true, message-analyzer's Rule
	// Engine still evaluates every rule normally, but logs what actions
	// it would have taken instead of publishing them — no real Telegram
	// action executes for this group while it's on.
	DryRunEnabled bool `json:"dry_run_enabled,omitempty"`

	// BanRevokeMessages (plan 018 §Phase A — "revoke_messages per-policy
	// به‌جای هاردکد"): whether banChatMember also deletes the banned
	// user's recent messages. A pointer, not a plain bool, so an unset
	// group keeps today's actual behavior (revoke = true, hardcoded before
	// this field existed) rather than a bare `bool` zero-value silently
	// flipping every existing group to "keep messages" the moment this
	// field was added.
	BanRevokeMessages *bool `json:"ban_revoke_messages,omitempty"`

	// RulePolicy (plan 009 §15.1, plan 023 Phase E) is a group's Rule
	// Engine configuration pointer — which built-in rules run, which
	// dynamic rule set is active, AI mode/budget. A pointer, not an
	// embedded struct, so an unconfigured group is unambiguously "no
	// policy set" rather than a zero-value policy that could be misread as
	// "AI enforce mode, budget 0." No reader exists yet — this is
	// capability/schema only, same "field before its first consumer"
	// precedent as plan 018 Phase D's Ephemeral field; Phase F (rule
	// management UI/lifecycle) is expected to be the first real consumer.
	RulePolicy *RulePolicy `json:"rule_policy,omitempty"`

	// Policies (plan 019 §Target Architecture, plan 026) is the future
	// per-feature punishment model — a nil map (every group today) means
	// "no policies configured," unambiguous without needing a pointer (a
	// map's nil zero-value is already safe to read, only unsafe to write
	// to, and nothing writes into a Settings value in place). No `Block*`
	// field below has been migrated to a policy yet — see
	// BlockFieldsToPolicyKeys() for the mapping a future migration would
	// use, not applied automatically.
	Policies map[models.PolicyKey]models.PolicySpec `json:"policies,omitempty"`

	// TopicOverrides (2026-08-18, explicit user request): per-forum-topic
	// lock overrides — e.g. a group where every topic blocks links except
	// one dedicated promotion topic. Keyed by message_thread_id (the
	// group's default "General" topic, and every non-forum group, never
	// appears here — see dispatcher's own MessageThreadID doc comment),
	// then by the same short toggle key /panel's lockToggles/advToggles
	// already use ("photo", "pin", "link", "forwarded", ...) — deliberately
	// not models.PolicyKey, a separate, narrower concept (Plan 019's
	// future per-feature punishment model) this feature has nothing to do
	// with. true = force-blocked in this topic even if the group default
	// allows it; false = force-allowed even if the group default blocks
	// it. A key absent from the inner map, or the topic absent from the
	// outer map, means "use the group-wide setting" — same
	// nil-means-inherit convention as Policies above. See EffectiveLock.
	TopicOverrides map[int64]map[string]bool `json:"topic_overrides,omitempty"`

	// AppVersion (2026-08-18, explicit user request — "وقتی چیزی اضافه یا
	// کم می‌کنیم ربات به‌هم نریزه") records which CurrentAppVersion this
	// group's document was last fully written under. Store.Get compares
	// it against CurrentAppVersion on every read; a mismatch (an older
	// group whose doc predates a field this code now expects, or was
	// never explicitly written for a field added later) triggers a
	// best-effort background no-op UpdateSettings, which — exactly like
	// /setup's own "materialize the complete current Settings shape"
	// re-run — reads the doc, changes nothing about any existing value,
	// and writes the FULL current shape back, so any newly added field
	// gets its default persisted without touching what's already there.
	// A brand-new group's own defaultSettings() sets this to
	// CurrentAppVersion directly, so a fresh /setup never re-triggers it.
	AppVersion int `json:"app_version,omitempty"`

	// ── Lock/settings expansion (2026-07-28) — closes the granularity gap
	// against Rose (missrose.org/docs) and DigiAnti's reference panels; see
	// project memory reference_rose_bot_docs.md / reference_digianti_panel_screenshots.md.
	// Structural locks (dispatcher.structuralMediaLocked / inline poll/
	// contact/location checks in routeMessage) — message deleted before it
	// ever reaches the Rule Engine.
	BlockPhoto     bool `json:"block_photo,omitempty"`
	BlockVideo     bool `json:"block_video,omitempty"`
	BlockGif       bool `json:"block_gif,omitempty"`
	BlockSticker   bool `json:"block_sticker,omitempty"`
	BlockVoice     bool `json:"block_voice,omitempty"`
	BlockAudio     bool `json:"block_audio,omitempty"`
	BlockVideoNote bool `json:"block_video_note,omitempty"`
	BlockPoll      bool `json:"block_poll,omitempty"`
	BlockContact   bool `json:"block_contact,omitempty"`
	BlockLocation  bool `json:"block_location,omitempty"`

	// Plan 017 Phase E / plan 031: content-type lock coverage gap closing
	// — dice/venue/game/story/giveaway/checklist carry no file_id (no
	// media/NSFW pipeline involvement, structural check only, same shape
	// as Poll/Contact/Location above). Off by default like every other
	// lock — this is a live dispatcher change, so nothing about existing
	// group behavior changes until an admin explicitly enables one.
	BlockDice      bool `json:"block_dice,omitempty"`
	BlockVenue     bool `json:"block_venue,omitempty"`
	BlockGame      bool `json:"block_game,omitempty"`
	BlockStory     bool `json:"block_story,omitempty"`
	BlockGiveaway  bool `json:"block_giveaway,omitempty"`
	BlockChecklist bool `json:"block_checklist,omitempty"`

	// Plan 089 Phase 1 (DigiAnti lock-parity batch, 2026-08-16): same
	// structural-check-only shape as the block above — no new Telegram
	// field carries a file_id, so none of these touch the media/NSFW
	// pipeline.
	BlockPin bool `json:"block_pin,omitempty"` // سنجاق: a dedicated toggle for the "pinned_message" service notification specifically, split out from the general BlockTelegramService catch-all
	// BlockJoinViaLink/BlockMemberAdded (2026-08-18): DigiAnti splits the
	// single "قفل سرویس" catch-all into "حذف پیام ورود با لینک" and "حذف
	// پیام افزودن عضو" — added at the user's explicit request, matching
	// their reference screenshot. Both key off the same new_chat_members
	// service message BlockTelegramService already covers; the only
	// distinguishing signal Telegram gives is whether the message's own
	// sender is the joining user (self-join, typically via invite link) or
	// someone else (that admin/member added them) — see routeMessage's
	// join handling for exactly how this is split.
	BlockJoinViaLink bool `json:"block_join_via_link,omitempty"` // ورود با لینک: a member who joined themselves (self == sender)
	BlockMemberAdded bool `json:"block_member_added,omitempty"`  // افزودن عضو: a member added to the group by someone else
	// BlockVideoChat (2026-08-18): DigiAnti's "حذف پیام‌های ویدیو چت" —
	// the video_chat_started/ended/scheduled/participants_invited service
	// messages, none of which carry a file_id (structural check only, same
	// shape as every other lock in this block).
	BlockVideoChat bool `json:"block_video_chat,omitempty"` // ویدیو چت: video_chat_started/ended/scheduled/participants_invited service messages
	// BlockCommunity (2026-08-21, Bot API 10.2 "Communities"): the
	// community_chat_added / community_chat_removed service messages
	// Telegram posts when this chat is added to or removed from a
	// Community (its new grouping of related chats). Same structural,
	// no-file_id shape as BlockVideoChat directly above — and same reason
	// for existing as a separate toggle rather than only living under the
	// blanket tgservice lock: a group that wants its own membership
	// churn quiet may still want to see community changes, which are
	// rare and structurally significant.
	BlockCommunity       bool `json:"block_community,omitempty"`        // کامیونیتی: community_chat_added/community_chat_removed service messages
	BlockSpoiler         bool `json:"block_spoiler,omitempty"`          // اسپویلر: has_media_spoiler on a photo/video/animation message
	BlockAnimatedSticker bool `json:"block_animated_sticker,omitempty"` // استیکر متحرک: distinct from the plain BlockSticker above
	BlockEditedMessage   bool `json:"block_edited_message,omitempty"`   // ویرایش پیام: an edited_message update whose content is plain text
	BlockEditedMedia     bool `json:"block_edited_media,omitempty"`     // ویرایش رسانه: an edited_message update whose content carries media
	BlockReply           bool `json:"block_reply,omitempty"`            // ریپلای: any reply_to_message within this same chat
	BlockExternalReply   bool `json:"block_external_reply,omitempty"`   // ریپلای خارجی: external_reply — quoting a message from a different chat

	// Plan 089 Phase 2 (2026-08-16) — structural locks, same shape as
	// Phase 1 above. See that plan's own "Phase 2 design decisions"
	// section for the reasoning behind each mapping.
	BlockGuestBot       bool `json:"block_guest_bot,omitempty"`       // ربات مهمان: a message from a bot that isn't one of this group's own registered Action Bots
	BlockAnonymousAdmin bool `json:"block_anonymous_admin,omitempty"` // هویت مخفی: sender_chat present (Telegram's "send as the group" feature)
	BlockPlainText      bool `json:"block_plain_text,omitempty"`      // متن: any ordinary text message, regardless of language/formatting
	BlockNumbers        bool `json:"block_numbers,omitempty"`         // اعداد: a phone_number entity
	BlockCode           bool `json:"block_code,omitempty"`            // کد: a code or pre (code block) entity
	BlockBold           bool `json:"block_bold,omitempty"`            // بولد: a bold entity
	BlockItalic         bool `json:"block_italic,omitempty"`          // ایتالیک: an italic entity
	// BlockHyperlink (هایپرلینک, 2026-08-29 explicit user request) is
	// deliberately separate from BlockLink/MaxLinksAllowed: a text_link
	// entity is a markdown-style MASKED link (Telegram's "[visible
	// text](url)" formatting, where the displayed text hides the real
	// destination) — the evasion DigiAnti's own lock list treats as its
	// own category, distinct from a plain pasted URL. LinkRule already
	// counts text_link toward «قفل لینک» too, so an admin who wants both
	// behaviors can enable either or both; this lock lets an admin block
	// specifically the masked form while still allowing plain link text.
	BlockHyperlink bool `json:"block_hyperlink,omitempty"` // هایپرلینک: a text_link (masked/markdown-style) entity

	// spec/44-CURRENT-STATE-MAPPING.md item #2 (2026-08-25): plain-text
	// pattern locks. BlockNumbers above only catches Telegram's own
	// structural phone_number entity (auto-linked numbers); BlockPhone
	// catches phone-shaped digit runs Telegram never entity-tags at all.
	BlockPhone bool `json:"block_phone,omitempty"` // تلفن: a phone-number-shaped digit run in plain text
	BlockEmail bool `json:"block_email,omitempty"` // ایمیل: an email address in plain text

	// Content locks (message-analyzer Rule Engine — see rules/checks_lang.go).
	BlockCyrillic     bool `json:"block_cyrillic,omitempty"`
	BlockEnglishText  bool `json:"block_english_text,omitempty"`
	BlockPersianText  bool `json:"block_persian_text,omitempty"`
	BlockZalgo        bool `json:"block_zalgo,omitempty"`
	BlockEmoji        bool `json:"block_emoji,omitempty"`
	BlockMention      bool `json:"block_mention,omitempty"`
	BlockDuplicateMsg bool `json:"block_duplicate_msg,omitempty"` // پیام تکراری: same text reposted by the same user in this group
	// BlockProfanity (plan 089 Phase 0): ProfanityRule (plan 088) has run
	// unconditionally since it shipped — no groupsettings field, no /panel
	// toggle, so an admin could never see it was on or turn it off. A
	// pointer, not a plain bool, so an unset group (every group as of this
	// field's introduction) keeps today's actual behavior (filter active)
	// rather than a bare bool zero-value silently disabling already-live
	// filtering the moment this field was added — same convention as
	// BanRevokeMessages above. See ProfanityEnabled().
	BlockProfanity *bool `json:"block_profanity,omitempty"`

	// MaxTextLength generalizes LongTextRule's threshold (character count)
	// from a hardcoded system default to a per-group override — nil means
	// "use the system default", same convention as MaxLinksAllowed.
	MaxTextLength *int `json:"max_text_length,omitempty"`
	// MinTextLength is MaxTextLength's mirror image (2026-09-03, DigiAnti's
	// own «قفل طول متن» screen carries both): the shortest message this
	// group accepts, in runes. Unlike MaxTextLength there is NO system
	// default to fall back on — nil means the check is off entirely, and
	// that is the only default. A minimum length is a genuinely new
	// enforcement behavior (ShortTextRule, message-analyzer), so it ships
	// disabled for every group per this project's "new behavior is opt-in"
	// rule (see AntiBetrayalEnabled / worker.go's adminReconcileEnabled for
	// the same precedent) and only ever runs where an admin explicitly set
	// a number. See ShortTextRule's own doc comment for why an empty
	// (media-only) message is never short-text.
	MinTextLength *int `json:"min_text_length,omitempty"`

	// ── Join-gate subsystem (2026-07-28, phase 3H) — Rose §4.3's captcha /
	// DigiAnti's تایید هویت, عضویت اجباری, اد اجباری. All three hook into
	// events-manager's handleJoin.
	CaptchaEnabled bool `json:"captcha_enabled,omitempty"`
	// CaptchaKickSecs is how long an unverified new member stays muted
	// before being auto-kicked (ban+immediate unban) — nil means "use the
	// system default" (see events-manager's defaultCaptchaKickSecs).
	CaptchaKickSecs *int `json:"captcha_kick_secs,omitempty"`
	// CaptchaType selects the challenge kind (plan 008 §9.1): "button"
	// (default, empty also means button — the original one-tap confirm) or
	// "digits"/"math"/"multi_choice" (a button-based multiple-choice
	// challenge with distractors, see events-manager/captcha.go). "image",
	// "poll" and "turnstile" are documented in the plan but not built this
	// pass — image needs CAPTCHA image rendering, poll needs a native
	// PollAnswer consumer, turnstile needs Mini App/HMAC infra outside this
	// session's scope; flagged as follow-ups, not silently skipped.
	CaptchaType string `json:"captcha_type,omitempty"`
	// CaptchaMaxAttempts bounds how many wrong picks a digits/math/
	// multi_choice challenge allows before an immediate kick instead of
	// waiting out the full timeout — nil means "use the system default"
	// (see events-manager's defaultCaptchaMaxAttempts). Unused by "button".
	CaptchaMaxAttempts *int `json:"captcha_max_attempts,omitempty"`
	// SkipVerifiedUsers, when true, bypasses every join-gate captcha for a
	// user who already holds a non-expired global verification
	// (shared/pgstore verified_users, plan 008 §9.2) — opt-in per group
	// since a global verification is asserted by whichever group's captcha
	// first verified the user, not something every group necessarily wants
	// to trust.
	SkipVerifiedUsers bool `json:"skip_verified_users,omitempty"`
	// ForcedJoinChannel, when non-empty, requires new members to also be a
	// member of this channel (e.g. "@channelusername") before they can
	// send messages — checked live via getChatMember, not cached, so
	// leaving the channel later isn't detected retroactively.
	ForcedJoinChannel string `json:"forced_join_channel,omitempty"`
	ForcedAddEnabled  bool   `json:"forced_add_enabled,omitempty"`
	// ForcedAddCount is how many members a new member must have added to
	// the group (member_adds table, prog.md /info's "تعداد اد") before
	// they're allowed to send messages. 0 is treated as 1 when
	// ForcedAddEnabled is on — same "plain int, sensible zero-value
	// fallback" convention as WarnLimit.
	ForcedAddCount int `json:"forced_add_count,omitempty"`

	// ── Emergency/Under-Attack mode (plan 008 §9.4) — /underattack,
	// /noattack. Whether emergency is *currently active* and its expiry
	// are runtime state (Redis TTL, shared/redisstore emergency.go), not
	// stored here — this struct only holds the durable policy defaults an
	// activation falls back to. EmergencyJoinPolicy is "mute" (default),
	// "kick", or "reject" (join requests only — see the join-request
	// consumer). EmergencyDefaultDurationSecs is /underattack's default
	// when no explicit duration argument is given.
	EmergencyJoinPolicy          string `json:"emergency_join_policy,omitempty"`
	EmergencyDefaultDurationSecs *int   `json:"emergency_default_duration_secs,omitempty"`

	// ── Night Mode (plan 008 §11.2) — /nightmode. StartHour/EndHour are
	// 0-23 in Timezone (IANA name, e.g. "Asia/Tehran"); EndHour <=
	// StartHour means the window wraps past midnight. Weekday filtering
	// ("روزهای هفته") and a real captured permission snapshot ("restore
	// همان snapshot، نه پیش‌فرض حدسی") are both out of scope this pass —
	// v1 locks/reopens every day via the same binary ActionLockGroup/
	// ActionReopenGroup mechanism sybil-detection's raid lockdown already
	// uses, not a captured arbitrary permission set. Both flagged as
	// follow-ups, not silently guessed at.
	NightModeEnabled   bool   `json:"night_mode_enabled,omitempty"`
	NightModeStartHour int    `json:"night_mode_start_hour,omitempty"`
	NightModeEndHour   int    `json:"night_mode_end_hour,omitempty"`
	NightModeTimezone  string `json:"night_mode_timezone,omitempty"`

	// ── Group Cleanup (پاکسازی گروه, 2026-09-03) — up to
	// maxGroupCleanupSlots (cmdhandler) daily times at which action-worker
	// deletes every message sent in this group SINCE THE PREVIOUS cleanup
	// run (whichever slot fired it). An empty/nil GroupCleanupHours is the
	// ONLY default and the feature's off switch, per this project's
	// unconditional "ships disabled by default" rule (see
	// action-worker/worker.go's adminReconcileEnabled and MinTextLength
	// above for the same rule applied elsewhere): a group that never opens
	// this panel screen and adds a slot is completely unaffected — no task
	// is ever scheduled for it.
	//
	// GroupCleanupHours holds 0-23 hour-of-day values, always kept unique
	// and sorted ascending by the panel's own add/edit logic
	// (paneladvgroupcleanup.go) — this project's inline-keyboard panel has
	// no free-form numeric input (panellifetime.go's own doc comment), so
	// every time value here is hour granularity, the same convention
	// NightModeStartHour/EndHour already use, not a judgment call specific
	// to this feature.
	//
	// GroupCleanupTimezone is the IANA name each hour is interpreted in —
	// set once (from the group's configured language, same as Night Mode's
	// own timezoneForGroupLanguage) the first time a slot is added, and
	// kept for as long as any slot exists.
	//
	// GroupCleanupLastMessageID is the durable cleanup boundary: the
	// highest message ID already deleted through, 0 meaning "unknown / no
	// baseline yet". This is deliberately the single most important safety
	// value this feature has — see handleGroupCleanupTask's own doc
	// comment (action-worker) for exactly how it is used and why an unknown
	// boundary always results in doing nothing rather than guessing a
	// range. It is shared by every slot in the group (whichever slot fires
	// next continues from wherever the last one — any slot — left off),
	// not per-slot state.
	GroupCleanupHours         []int  `json:"group_cleanup_hours,omitempty"`
	GroupCleanupTimezone      string `json:"group_cleanup_timezone,omitempty"`
	GroupCleanupLastMessageID int64  `json:"group_cleanup_last_message_id,omitempty"`

	// ── Points/Levels (plan 008 §14.1) — explicitly optional/P3, plugin-
	// like: PointsEnabled gates message-analyzer's per-message award
	// entirely, so a group that never enables this pays zero extra cost.
	PointsEnabled bool `json:"points_enabled,omitempty"`
	// PointsPerMessage/PointsCooldownSecs default to sensible system
	// values (see message-analyzer's own constants) when zero — same
	// "plain int, sensible zero-value fallback" convention as WarnLimit.
	PointsPerMessage   int `json:"points_per_message,omitempty"`
	PointsCooldownSecs int `json:"points_cooldown_secs,omitempty"`
	// PointsPerLevel: every this-many points is one level (plan 008
	// §14.1's "level rule per-group") — 0 means "use the system default".
	PointsPerLevel int `json:"points_per_level,omitempty"`

	// ── Report Violation (گزارش تخلف, 2026-09-03) — the settings behind
	// the «گزارش» reply-command (command-handler's report.go), which until
	// now had no configuration of any kind: it always ran, and always
	// notified by tagging every human admin in the group. DigiAnti's own
	// equivalent screen has a master switch plus two independent
	// notification modes, so these three fields mirror exactly that shape.
	//
	// ReportEnabled and ReportTagAdmins are *bool, not bool, precisely
	// because both describe behavior that is ALREADY LIVE in every group
	// today: a plain bool's zero value would silently switch off a working
	// command the moment this field shipped. nil therefore means "keep
	// doing what this group already does" (= on) — the same reasoning, and
	// the same pointer convention, as BlockProfanity above. See
	// ReportViolationEnabled()/ReportTagAdminsEnabled().
	//
	// ReportNotifyOwner is the one genuinely NEW behavior here (a private
	// message to the group's creator on each report), so it IS a plain
	// bool: its zero value is off, and it stays off for every existing
	// group until an admin turns it on from /panel.
	ReportEnabled     *bool `json:"report_enabled,omitempty"`
	ReportTagAdmins   *bool `json:"report_tag_admins,omitempty"`
	ReportNotifyOwner bool  `json:"report_notify_owner,omitempty"`

	// LogChannelID, when nonzero, is a chat/channel this group's
	// moderation events are mirrored into (plan 008 §8.6) — ban/unban/
	// mute/unmute/kick/warn, promote/demote, and settings changes.
	// Deliberately a notification projection, not a replacement for
	// PostgreSQL's audit_log (the real source of truth): a failed send to
	// this channel must never roll back or block the moderation action
	// that triggered it. Set via /setlogchannel.
	LogChannelID int64 `json:"log_channel_id,omitempty"`

	// Filters/Exemptions/Titles: folded into the same per-group document
	// (and therefore the same cached snapshot) at the user's request —
	// "همشون رو داخل یه چیزی می‌ذاریم... با یه ریکوئست کل اطلاعات یه
	// گروه رو می‌تونیم بگیریم" — prog.md §15.2's own suggested
	// group_settings schema already lists "filters": {} as a field here,
	// not a separate collection; exemptions/titles are this project's own
	// extensions but follow the identical reasoning (small, bounded,
	// per-group config — unlike notes, which stay their own collection
	// since they're closer to unbounded content). Map key is the trigger
	// for Filters, strconv.FormatInt(userID, 10) for Exemptions/Titles.
	// Because these now live inside the same cached snapshot every
	// message-analyzer pass already fetches for AntiSpamEnabled etc.,
	// isExempt/matchFilter (services/message-analyzer/msganalyzer/
	// filters.go) need zero additional Mongo or Redis calls at all — pure
	// map lookups on a value the caller already has in hand.
	Filters      map[string]FilterEntry      `json:"filters,omitempty"`
	MediaFilters map[string]MediaFilterEntry `json:"media_filters,omitempty"`
	Exemptions   map[string]ExemptionEntry   `json:"exemptions,omitempty"`
	Titles       map[string]TitleEntry       `json:"titles,omitempty"`
	// VIPs (plan 089 Phase 2) — see VIPEntry's own doc comment.
	VIPs map[string]VIPEntry `json:"vips,omitempty"`

	// RulesTemplate is /rules' content — text/media/buttons, set by
	// /setrules (plan 008 §8.4/§6.1). Supersedes the plain-text-only
	// `Rules string` field from an earlier phase (this pass is that
	// "later phase" the earlier comment deferred to); no production data
	// depended on the old field, so it was replaced rather than kept
	// alongside a second parallel representation.
	RulesTemplate MessageTemplate `json:"rules_template,omitempty"`

	// WelcomeEnabled (above, already existed) is the on/off switch /panel's
	// لاک toggle flips; WelcomeTemplate is its content, set by /setwelcome
	// (plan 008 §8.5). Kept as two fields instead of folding Enabled into
	// the template so the existing panel toggle wiring (which closes over
	// a plain bool) never needed to change.
	WelcomeTemplate MessageTemplate `json:"welcome_template,omitempty"`

	// Goodbye is new this phase — Enabled and Template both, since no
	// on/off switch existed before at all.
	GoodbyeEnabled  bool            `json:"goodbye_enabled,omitempty"`
	GoodbyeTemplate MessageTemplate `json:"goodbye_template,omitempty"`

	// DisabledCommands holds canonical command IDs (shared/commands.ID
	// strings, never a translated trigger word) this group has turned off
	// via /disable (plan 008 §8.7). DeleteDisabledInvocations, when true,
	// also deletes the triggering message instead of just silently
	// ignoring it. Commands in ProtectedCommands can never appear here —
	// enforced at write time by AddDisabledCommand, not just at read time.
	DisabledCommands          []string `json:"disabled_commands,omitempty"`
	DeleteDisabledInvocations bool     `json:"delete_disabled_invocations,omitempty"`

	// AllowedUsernames / AllowedForwardSources (plan 089 Phase 2, یوزرنیم
	// مجاز / فوروارد مجاز): small per-group whitelists exempting specific
	// @usernames from BlockMention and specific forward-origin chats
	// (username or numeric chat id, as a string) from BlockForwarded — a
	// plain []string, same shape as DisabledCommands, not a growing content
	// log like notes/filters.
	AllowedUsernames      []string `json:"allowed_usernames,omitempty"`
	AllowedForwardSources []string `json:"allowed_forward_sources,omitempty"`
	// BlockForwardedChannel/BlockForwardedUser (2026-08-29 redesign,
	// replacing the short-lived ForwardLockMode string field from earlier
	// the same day) — two genuinely independent locks, each an ordinary
	// toggleKeyToPolicyKey entry ("forward.channel"/"forward.user") with
	// its own PolicySpec, exactly like every other lock. Direct user
	// correction of the first design: "الان داری اشتباه میکنی قفل فوروارد
	// باید مثل policies باشه... اگه کاربر رو زد میتونه اکشن جدا از کانال
	// بهش بده" — a standalone mode-picker screen with one shared
	// enforcement action was the wrong shape; an admin needs to give
	// «فوروارد از کانال» and «فوروارد از کاربر» DIFFERENT actions (e.g.
	// delete channel-forwards, mute users who forward), which only works
	// if they are two separate policy-driven locks, not one field with
	// three string values.
	//
	// BlockForwarded (unchanged, "fwd"/"forward.any") is now the "همه"
	// convenience: turning it on still blocks every origin the way it
	// always has (its own PolicyKey's action applies uniformly) — it does
	// NOT enable/disable these two independently, and toggling either of
	// these two independently does not touch BlockForwarded. All three
	// checked in rules.ForwardedRule.Evaluate; "hidden_user" origin
	// counts as "user" for BlockForwardedUser, same reasoning the removed
	// ForwardLockMode field's own comment gave (a forward-privacy user is
	// still a real person forwarding, just anonymous to the sender).
	BlockForwardedChannel bool `json:"block_forwarded_channel,omitempty"`
	BlockForwardedUser    bool `json:"block_forwarded_user,omitempty"`
	// AllowedDomains (2026-08-25, "این ها رو میتونی وایت لیست کنی؟"): a
	// domain in this list never counts toward LinkRule's link limit, so an
	// admin can keep «قفل لینک» on for spam links while still allowing a
	// specific site (e.g. their own channel/shop).
	AllowedDomains []string `json:"allowed_domains,omitempty"`

	// TempMediaSecs (plan 089 Phase 2, رسانه موقت): when set, any
	// user-sent media message is auto-deleted this many seconds after it's
	// posted — reuses action-worker's existing scheduleMessageDelete/
	// DeleteAfterSeconds mechanism (built for the bot's own sends) rather
	// than a new scheduling path. nil means the feature is off (default).
	TempMediaSecs *int `json:"temp_media_secs,omitempty"`

	// ChatStatus (Plan 017 Phase B, sub-step 2 — plan 050) is a snapshot of
	// getChat's ChatFullInfo group-status fields (join_by_request,
	// has_visible_history, slow_mode_delay, has_aggressive_anti_spam_enabled,
	// unrestrict_boost_count) — grep-confirmed genuinely missing (plan 037's
	// scope boundary) until this pass. Refreshed periodically by
	// action-worker's chat_status_sweep (disabled by default, see
	// CHAT_STATUS_SWEEP_ENABLED), mirroring plan 037's admin_reconcile_sweep
	// exactly — not looked up live per-request, since these fields change
	// rarely and a live getChat call on every /chatstatus invocation would
	// add an avoidable Telegram round-trip to a command path for data that's
	// cheap to keep fresh in the background instead. A nil pointer means the
	// sweep has never reached this group yet (distinct from a populated
	// snapshot where every field is legitimately false/zero) — same
	// "pointer means not-yet-known" convention as RulePolicy/
	// BanRevokeMessages above.
	ChatStatus *ChatStatus `json:"chat_status,omitempty"`

	// MessageLifetimeDefault/MessageLifetimeSurfaces (Plan 015 Phase B,
	// item 3 — plan 057 built the type/precedence layer these fields
	// store) are the group-level and per-surface levels of §5.2's
	// precedence chain. A nil MessageLifetimeDefault/empty
	// MessageLifetimeSurfaces means "nothing configured for this group" —
	// same "pointer/nil-map means not-yet-known" convention as
	// RulePolicy/ChatStatus above, and the same "field before its first
	// consumer" precedent as plan 018 Phase D's Ephemeral field: nothing
	// reads these yet (no producer resolves lifetime through
	// ResolveMessageLifetime, no /panel UI sets them — both are plan 015
	// Phase B's still-open items 2 (adapter wiring) and 4 (panel UI)).
	// MessageLifetimeSchemaVersion records which shape
	// MessageLifetimeDefault/MessageLifetimeSurfaces were written in, so a
	// future schema change can detect and handle an older stored shape
	// instead of misreading it — see CurrentMessageLifetimeSchemaVersion.
	MessageLifetimeSchemaVersion int                                      `json:"message_lifetime_schema_version,omitempty"`
	MessageLifetimeDefault       *MessageLifetimePolicy                   `json:"message_lifetime_default,omitempty"`
	MessageLifetimeSurfaces      map[MessageSurface]MessageLifetimePolicy `json:"message_lifetime_surfaces,omitempty"`
}

// CurrentMessageLifetimeSchemaVersion is the shape
// Settings.MessageLifetimeDefault/MessageLifetimeSurfaces are written in
// today. A stored document whose MessageLifetimeSchemaVersion is nonzero
// and does NOT match this constant predates or postdates a shape this
// build understands — the store layer degrades that case to "nothing
// configured" (nil/empty) rather than guessing at an unknown shape,
// mirroring MessageLifetimeMode.IsValid's own fail-closed posture.
const CurrentMessageLifetimeSchemaVersion = 1

// ChatStatus is the ChatFullInfo group-status subset — see Settings.
// ChatStatus's own doc comment for the full rationale.
type ChatStatus struct {
	JoinByRequest                bool `json:"join_by_request,omitempty"`
	HasVisibleHistory            bool `json:"has_visible_history,omitempty"`
	SlowModeDelay                int  `json:"slow_mode_delay,omitempty"`
	HasAggressiveAntiSpamEnabled bool `json:"has_aggressive_anti_spam_enabled,omitempty"`
	UnrestrictBoostCount         int  `json:"unrestrict_boost_count,omitempty"`
	// UpdatedAt is the unix timestamp (seconds) the sweep last wrote this
	// snapshot — shown by /chatstatus so an admin can judge how stale the
	// data might be, same transparency /report and /id already give around
	// their own live-vs-cached data.
	UpdatedAt int64 `json:"updated_at,omitempty"`
	// Permissions is the group's own default ChatPermissions, captured by
	// the same sweep — the fix for a real bug (found 2026-08-15): unmuting a
	// user or reopening a locked group used to always set every one of
	// Telegram's 16 ChatPermissions flags to true, discarding whatever
	// restrictive defaults the group actually had (e.g. "members can't pin
	// messages" or "members can't change info") in favor of "everyone can do
	// everything." nil (no sweep snapshot yet) keeps the old all-true
	// behavior — strictly no worse than before, not a regression.
	Permissions *ChatPermissionsSnapshot `json:"permissions,omitempty"`
}

// ChatPermissionsSnapshot mirrors Telegram's own ChatPermissions object
// (all 16 current flags, traced the same way action-worker's
// allChatPermissionsJSON already was — see that function's own doc comment
// for the changelog-entry-by-entry trace).
type ChatPermissionsSnapshot struct {
	CanSendMessages       bool `json:"can_send_messages"`
	CanSendAudios         bool `json:"can_send_audios"`
	CanSendDocuments      bool `json:"can_send_documents"`
	CanSendPhotos         bool `json:"can_send_photos"`
	CanSendVideos         bool `json:"can_send_videos"`
	CanSendVideoNotes     bool `json:"can_send_video_notes"`
	CanSendVoiceNotes     bool `json:"can_send_voice_notes"`
	CanSendPolls          bool `json:"can_send_polls"`
	CanSendOtherMessages  bool `json:"can_send_other_messages"`
	CanAddWebPagePreviews bool `json:"can_add_web_page_previews"`
	CanChangeInfo         bool `json:"can_change_info"`
	CanInviteUsers        bool `json:"can_invite_users"`
	CanPinMessages        bool `json:"can_pin_messages"`
	CanManageTopics       bool `json:"can_manage_topics"`
	CanEditTag            bool `json:"can_edit_tag"`
	CanReactToMessages    bool `json:"can_react_to_messages"`
}

// RulePolicy is a group's Rule Engine configuration — plan 009 §15.1's
// exact field list. See Settings.RulePolicy's own doc comment for why this
// is a pointer field there.
type RulePolicy struct {
	EnabledBuiltinRules    []string `json:"enabled_builtin_rules,omitempty"`
	ActiveRuleSetID        string   `json:"active_rule_set_id,omitempty"`
	ActiveRuleSetVersion   int      `json:"active_rule_set_version,omitempty"`
	DisabledDynamicRuleIDs []string `json:"disabled_dynamic_rule_ids,omitempty"`
	ShadowRuleIDs          []string `json:"shadow_rule_ids,omitempty"`
	AIEnabled              bool     `json:"ai_enabled,omitempty"`
	// AIMode is one of "off"|"shadow"|"review"|"enforce" (plan 009 §15.1)
	// — kept as a plain string rather than a typed enum since no code
	// reads or validates it yet (Phase G, blocked on OPENROUTER_API_KEY);
	// a typed enum with no consumer would just be an unenforced label.
	AIMode            string             `json:"ai_mode,omitempty"`
	AIBudgetPerMinute int                `json:"ai_budget_per_minute,omitempty"`
	ReviewThresholds  map[string]float64 `json:"review_thresholds,omitempty"`
}

// MaxDisabledCommands bounds Settings.DisabledCommands (plan 008 §6.1's
// "سقف تعداد" requirement for any bounded array in group_settings) — the
// full command registry is under 60 entries, so this is generous, not a
// real constraint on legitimate use.
const MaxDisabledCommands = 60

// MaxAllowedUsernames/MaxAllowedDomains bound Settings.AllowedUsernames/
// AllowedDomains, same "سقف تعداد" reasoning as MaxDisabledCommands.
const MaxAllowedUsernames = 100
const MaxAllowedDomains = 100

// ProtectedCommands can never be disabled (plan 008 §8.7: "فرمان‌های
// حیاتی setup/panel/help و فرمان‌های مالک bot نباید به‌سادگی lockout
// شوند"). Canonical IDs as plain strings (not shared/commands.ID) since
// groupsettings must not import shared/commands — that package already
// imports groupsettings for permission bits, and a cycle would follow.
var ProtectedCommands = map[string]bool{
	"setup": true, "panel": true,
	"superpanel": true, "addsuperadmin": true, "removesuperadmin": true,
	"disable": true, "enable": true, "disabled": true,
}

// IsCommandDisabled reports whether cmd is in DisabledCommands — cmd must
// already be a canonical ID (the caller resolves triggers first).
func (s Settings) IsCommandDisabled(cmd string) bool {
	return slices.Contains(s.DisabledCommands, cmd)
}

// ProfanityEnabled resolves BlockProfanity's nil-means-true default — see
// that field's own doc comment.
func (s Settings) ProfanityEnabled() bool {
	return s.BlockProfanity == nil || *s.BlockProfanity
}

// ReportViolationEnabled resolves ReportEnabled's nil-means-true default —
// «گزارش» has worked unconditionally in every group since it shipped, so an
// unset field must keep meaning "on". See the field's own doc comment.
func (s Settings) ReportViolationEnabled() bool {
	return s.ReportEnabled == nil || *s.ReportEnabled
}

// ReportTagAdminsEnabled resolves ReportTagAdmins' nil-means-true default —
// tagging every admin is exactly what report.go has always done.
func (s Settings) ReportTagAdminsEnabled() bool {
	return s.ReportTagAdmins == nil || *s.ReportTagAdmins
}

// AdRestrictive reports whether this group — or, in a forum, this
// specific topic — actually forbids advertising, which is the
// precondition for treating a promotional message here as evidence of
// anything (2026-08-18, explicit user requirement: "بعضی از گروه‌ها برای
// تبلیغات هستن... اگه قفل لینک باز بود و فروارد باز بود خیلی روی
// شناسایی تبچی‌ها تاثیر نزاره چون باعث میشه همه‌ی افراد داخل اون چت رو
// به عنوان تبچی شناسایی بشه").
//
// The test is deliberately "does this group ban links OR forwards" — a
// group that allows both has, by its own configuration, declared that
// promotional content is welcome, so posting it there says nothing about
// the sender. Resolved through EffectiveLock so a single advertising
// TOPIC inside an otherwise strict forum group is excluded on its own,
// without disarming detection for the rest of that group.
func (s Settings) AdRestrictive(topicID int64) bool {
	linkLocked := s.EffectiveLock(topicID, "link", s.MaxLinksAllowed != nil && *s.MaxLinksAllowed == 0)
	forwardLocked := s.EffectiveLock(topicID, "fwd", s.BlockForwarded)
	return linkLocked || forwardLocked
}

// EffectiveLock resolves whether a lock identified by key is active for a
// specific message, honoring TopicOverrides before falling back to the
// group-wide groupDefault (2026-08-18). topicID is the message's
// message_thread_id — 0 for a non-forum group or a message in the
// default "General" topic, which never has an override and always uses
// groupDefault directly (the common case, checked first so it costs
// nothing beyond the map's own nil check).
func (s Settings) EffectiveLock(topicID int64, key string, groupDefault bool) bool {
	if topicID == 0 || s.TopicOverrides == nil {
		return groupDefault
	}
	if overrides, ok := s.TopicOverrides[topicID]; ok {
		if v, ok := overrides[key]; ok {
			return v
		}
	}
	return groupDefault
}

// MaxTemplateTextLength bounds MessageTemplate.Text — Rules/Welcome/
// Goodbye all live inside the same per-group document as everything else,
// unlike notes/evidence which get their own unbounded-content collection
// (plan 008 §6.1's Mongo sizing rule).
const MaxTemplateTextLength = 4000

// MaxTemplateButtons bounds MessageTemplate.Buttons per message (plan 008
// §6.1's "سقف تعداد و اندازه" requirement for any bounded map/array in
// group_settings).
const MaxTemplateButtons = 8

// MessageTemplate is a reusable text/media/buttons/auto-delete message
// definition (plan 008 §6.1) — backs /rules, welcome, and goodbye. Text
// may contain placeholders (see RenderTemplate) substituted at send time,
// never stored pre-rendered.
type MessageTemplate struct {
	Text      string           `json:"text,omitempty"`
	MediaType string           `json:"media_type,omitempty"` // "" | photo | video | animation | document
	FileID    string           `json:"file_id,omitempty"`
	Buttons   []TemplateButton `json:"buttons,omitempty"`
	// DeleteAfterSecs, when set and > 0, auto-deletes the sent message
	// after this many seconds (nil/0 = keep it).
	DeleteAfterSecs *int      `json:"delete_after_secs,omitempty"`
	SetBy           int64     `json:"set_by,omitempty"`
	UpdatedAt       time.Time `json:"updated_at,omitempty"`
}

// IsEmpty reports whether this template has no content at all — used to
// distinguish "never configured" from "configured with empty text but a
// button/media" and to decide whether /rules should show the "no rules"
// fallback.
func (t MessageTemplate) IsEmpty() bool {
	return t.Text == "" && t.FileID == "" && len(t.Buttons) == 0
}

// TemplateButton is one inline URL button on a MessageTemplate — Rose's
// own welcome/rules button shape, restricted to URL buttons only (no
// callback buttons: a template is admin-authored content, not a live UI
// surface with server-side state behind it).
type TemplateButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// FilterEntry is one blocked word/phrase — see Settings.Filters. A message
// containing it gets deleted (DigiAnti's کلمات فیلتر); this is deliberately
// not an auto-reply — that's what notes (Settings via mongostore's own
// notes collection) are for. Originally built the other way around
// (trigger→reply content, Rose's own "filters" concept) — corrected
// 2026-08-13 per direct user feedback: "فیلتر یعنی وقتی اون کلمه توی متن
// بود حذف یا کاری بکن نه این که بیا اون رو پاسخ بده."
type FilterEntry struct {
	SetBy     int64     `json:"set_by"`
	UpdatedAt time.Time `json:"updated_at"`
}

// MediaFilterEntry blocks one exact Telegram media object. The map key is
// file_unique_id (stable across bots and resends); MediaType is retained for
// readable administration output.
type MediaFilterEntry struct {
	MediaType string    `json:"media_type"`
	SetBy     int64     `json:"set_by"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ExemptionEntry is one user's exemption in a group — see
// Settings.Exemptions.
type ExemptionEntry struct {
	AddedBy   int64     `json:"added_by"`
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// VIPEntry is one user's VIP status in a group (plan 089 Phase 2, اعضای
// ویژه) — same shape and Rule-Engine-immunity behavior as ExemptionEntry,
// kept a deliberately separate map (not aliased to Exemptions) so /panel's
// لیست‌ها stats line can show two real, independently meaningful counts
// (اعضای ویژه vs معاف‌شدگان), matching DigiAnti's own panel.
type VIPEntry struct {
	AddedBy   int64     `json:"added_by"`
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// TitleEntry is one user's custom title in a group — see Settings.Titles.
type TitleEntry struct {
	Title     string    `json:"title"`
	SetBy     int64     `json:"set_by"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Admin is one user's permissions in one group.
type Admin struct {
	UserID      int64      `json:"user_id"`
	Permissions int        `json:"permissions"`
	Source      string     `json:"source"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

// Snapshot is the full per-group state cached in Redis: settings + admins +
// a version that increments on every write, so a reader can tell whether
// what it's holding is current.
type Snapshot struct {
	GroupID   int64     `json:"group_id"`
	Version   int64     `json:"version"`
	Settings  Settings  `json:"settings"`
	Admins    []Admin   `json:"admins"`
	UpdatedAt time.Time `json:"updated_at"`
	// Degraded marks a snapshot assembled from a failed durable read
	// (settings or admins): Settings may be system defaults and the
	// immunity lists (VIPs/Exemptions/Admins) may be empty because the
	// read failed, not because the group has none. Such a snapshot may
	// back a panel display, but it must never be the basis of a punitive
	// action — ImmunityInSnapshot reports it as unknown (fail-closed),
	// and it is never written to the Redis cache.
	Degraded bool `json:"degraded,omitempty"`
}

// defaultSettings mirrors the old Postgres `groups` table's column defaults,
// used when a group has no settings document yet.
func defaultSettings() Settings {
	autoDeleteSecs := DefaultAutoDeleteSecs
	return Settings{
		AntiSpamEnabled:     true,
		NSFWEnabled:         true,
		CrossGroupEnabled:   true,
		WarnLimit:           3,
		WarnLimitAction:     models.PolicyActionMute,
		WarnLimitDuration:   DefaultWarnLimitDurationSecs,
		Language:            "fa",
		AutoDeleteSecs:      &autoDeleteSecs,
		BotMessageDedupSecs: DefaultBotMessageDedupSecs,
		CommandCleanupSecs:  DefaultCommandCleanupSecs,
		// AntiBetrayalEnabled stays false (opt-in — see its own doc comment
		// on Settings, above); the window/threshold defaults are set here
		// regardless, so they're already correct the moment an owner turns
		// it on, matching the observed DigiAnti defaults.
		AntiBetrayalWindowMinutes: DefaultAntiBetrayalWindowMinutes,
		AntiBetrayalMaxActions:    DefaultAntiBetrayalMaxActions,
		AppVersion:                CurrentAppVersion,
	}
}

// DefaultAntiBetrayalWindowMinutes/DefaultAntiBetrayalMaxActions (plan 090)
// match the observed defaults on a live DigiAnti instance's own Anti-Betrayal
// settings screen (10 minutes / 8 actions).
const (
	DefaultAntiBetrayalWindowMinutes = 10
	DefaultAntiBetrayalMaxActions    = 8
)

const (
	// DefaultAutoDeleteSecs changed from 180 to 0 (= keep forever, see
	// LegacyAutoDeleteSecsToPolicy's own "<= 0 یعنی keep" doc comment) on
	// 2026-08-29, direct live user report: "چرا تمام پیام‌ها بعد از یه
	// زمانی پاک می‌شن حتی پیام استارت" (why do ALL messages get deleted
	// after a while, even the /start message). Every ActionSendMessage
	// this project sends — command confirmations, /start's own reply,
	// everything — goes through mutetracking.go's deleteAfterSeconds,
	// which resolves this exact default whenever a group has never
	// explicitly configured its own auto-delete duration (see
	// resolveMessageLifetimePolicy/LegacyAutoDeleteSecsToPolicy). 180s
	// was this project's own inherited default (mirroring "the old
	// Postgres groups table's own column default," per this const's
	// original neighboring comment) — never something an admin opted
	// into, and clearly not what a real admin wants for e.g. /start's
	// reply in their own private chat with the bot. Existing groups
	// already storing the OLD 180 default (not a real customization) are
	// self-healed back to "keep" by legacyAutoDeleteSecsMigration below,
	// the same AppVersion-bump mechanism this file already uses for
	// additive field backfills.
	DefaultAutoDeleteSecs      = 0
	DefaultBotMessageDedupSecs = 60
	DefaultCommandCleanupSecs  = 180
)

// legacyAutoDeleteSecsPre20260829 is the OLD DefaultAutoDeleteSecs value
// (180) that every pre-existing group's stored Settings document has,
// purely because it was the default at the time — not a real admin
// choice (an admin who explicitly wants a 3-minute auto-delete would have
// to have picked exactly the same number as the old default by
// coincidence, vanishingly unlikely). Named separately from the live
// DefaultAutoDeleteSecs constant above specifically so this migration's
// intent (match the OLD default, regardless of what the live default is
// today or becomes in the future) never silently changes meaning if
// DefaultAutoDeleteSecs is edited again later.
const legacyAutoDeleteSecsPre20260829 = 180

// CurrentAppVersion (2026-08-18) is bumped by hand exactly once per
// deploy that adds/renames/removes a Settings field an existing group's
// document might be missing — never per every unrelated code change.
// Store.Get uses it (see Settings.AppVersion's own doc comment) to
// self-heal a group's persisted document without an admin ever needing
// to manually re-run /setup.
// Bumped to 2 on 2026-08-18 by BlockTabchi (قفل تبچی) — the first real
// use of this mechanism: every existing group's document gets the new
// field's default persisted on its next read, with no admin action and
// no existing value touched.
// Bumped to 9 on 2026-08-29 for the DefaultAutoDeleteSecs 180->0 default
// change (see that constant's own doc comment) — this version's backfill
// (applyVersionMigrations) resets a group's stored AutoDeleteSecs back to
// unset when it's still exactly the OLD default, so existing groups get
// the same "keep by default" behavior new groups now get automatically,
// without touching a value any admin genuinely customized to something
// else.
// Bumped to 10 on 2026-08-31 (plan 090) for AntiBetrayalWindowMinutes/
// AntiBetrayalMaxActions: a pre-existing group's document has never written
// these keys, so they decode as the Go zero value (0), which would make the
// Anti-Betrayal Lua script divide-by-zero its window/threshold math the
// instant an owner enabled it without ever having touched this new setting.
// This version's backfill sets both to the same package defaults
// defaultSettings() already gives a brand-new group. AntiBetrayalEnabled
// itself needs no backfill — its zero value (false) already matches this
// feature's own opt-in default (see the field's own doc comment).
// Bumped to 11 on 2026-09-03 for MinTextLength, ReportEnabled,
// ReportTagAdmins and ReportNotifyOwner. This version deliberately carries
// NO entry in applyVersionMigrations: every one of the four is designed so
// that a pre-existing document's missing key already decodes to exactly the
// value that group should have — nil MinTextLength = check off, nil
// ReportEnabled/ReportTagAdmins = today's live «گزارش» behavior preserved
// (they are *bool for precisely this reason), false ReportNotifyOwner = the
// new owner-DM stays off until an admin opts in. The bump is still made, per
// this constant's own contract, so a group's stored AppVersion honestly
// records which field set its document was written against.
// Bumped to 12 on 2026-09-03 for GroupCleanupHours, GroupCleanupTimezone
// and GroupCleanupLastMessageID (پاکسازی گروه). Same reasoning as version
// 11's own bump, no entry needed in applyVersionMigrations: a pre-existing
// document's missing keys already decode to nil/""/0, which is exactly
// "no slots configured, feature off" — see GroupCleanupHours's own doc
// comment.
const CurrentAppVersion = 12

// applyVersionMigrations runs every one-time backfill a group's document
// needs to catch up from its stored AppVersion to CurrentAppVersion —
// called from maybeBackfillVersion. Each migration checks its own
// precondition (never assumes the document is at any particular prior
// version) so this stays correct however far behind a document is.
func applyVersionMigrations(fromVersion int, s *Settings) {
	if fromVersion < 9 && s.AutoDeleteSecs != nil && *s.AutoDeleteSecs == legacyAutoDeleteSecsPre20260829 {
		s.AutoDeleteSecs = nil
	}
	if fromVersion < 10 {
		if s.AntiBetrayalWindowMinutes == 0 {
			s.AntiBetrayalWindowMinutes = DefaultAntiBetrayalWindowMinutes
		}
		if s.AntiBetrayalMaxActions == 0 {
			s.AntiBetrayalMaxActions = DefaultAntiBetrayalMaxActions
		}
	}
}

// DefaultSettings is the exported form of defaultSettings, for callers (e.g.
// the /setup command) that need to explicitly persist the system defaults
// rather than just relying on Get's implicit fallback.
func DefaultSettings() Settings {
	return defaultSettings()
}
