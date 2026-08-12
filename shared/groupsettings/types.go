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

// Settings is a group's full configuration. Pointer fields are "unset — use
// the caller's system-default env var," matching the convention already
// used for FloodMaxMsgs/MaxLinksAllowed before this package existed. This
// struct's json tags are the exact shape cached in Redis — no separate
// serialization layer.
type Settings struct {
	AntiSpamEnabled   bool `json:"anti_spam_enabled"`
	NSFWEnabled       bool `json:"nsfw_scan_enabled"`
	CrossGroupEnabled bool `json:"cross_group_enabled"`
	FloodMaxMsgs      *int `json:"flood_max_msgs,omitempty"`
	FloodWindowSecs   *int `json:"flood_window_secs,omitempty"`
	MaxLinksAllowed   *int `json:"max_links_allowed,omitempty"`
	WarnLimit         int  `json:"warn_limit"`

	BlockForwarded     bool `json:"block_forwarded"`
	MaxHashtagsAllowed *int `json:"max_hashtags_allowed,omitempty"`
	BlockInlineBots    bool `json:"block_inline_bots"`
	AutoDeleteSecs     *int `json:"auto_delete_secs,omitempty"`

	// The remaining fields are /setup's named "locks" (prog.md's DigiAnti-
	// style install message) — each backs a real enforcement path, not just
	// the confirmation text.
	BlockFiles           bool `json:"block_files"`            // قفل فایل: delete document/file messages
	BlockTelegramService bool `json:"block_telegram_service"` // قفل سرویس تلگرام: delete pin/service notifications
	BlockUnknownBots     bool `json:"block_unknown_bots"`     // قفل ورود ربات: kick non-whitelisted bots added to the group
	BlockBotAdder        bool `json:"block_bot_adder"`        // قفل اد کننده ربات: punish whoever added an unknown bot
	BlockPublicCommands  bool `json:"block_public_commands"`  // قفل دستورات عمومی: utility commands (price/weather/...) admin-only
	WelcomeEnabled       bool `json:"welcome_enabled"`        // خوش‌آمدگویی: send a welcome message on join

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

	// Content locks (message-analyzer Rule Engine — see rules/checks_lang.go).
	BlockCyrillic     bool `json:"block_cyrillic,omitempty"`
	BlockEnglishText  bool `json:"block_english_text,omitempty"`
	BlockPersianText  bool `json:"block_persian_text,omitempty"`
	BlockZalgo        bool `json:"block_zalgo,omitempty"`
	BlockEmoji        bool `json:"block_emoji,omitempty"`
	BlockMention      bool `json:"block_mention,omitempty"`
	BlockDuplicateMsg bool `json:"block_duplicate_msg,omitempty"` // پیام تکراری: same text reposted by the same user in this group

	// MaxTextLength generalizes LongTextRule's threshold (character count)
	// from a hardcoded system default to a per-group override — nil means
	// "use the system default", same convention as MaxLinksAllowed.
	MaxTextLength *int `json:"max_text_length,omitempty"`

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
	Filters    map[string]FilterEntry    `json:"filters,omitempty"`
	Exemptions map[string]ExemptionEntry `json:"exemptions,omitempty"`
	Titles     map[string]TitleEntry     `json:"titles,omitempty"`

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

// FilterEntry is one auto-reply trigger→content pair — see Settings.Filters.
type FilterEntry struct {
	Content   string    `json:"content"`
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
}

// defaultSettings mirrors the old Postgres `groups` table's column defaults,
// used when a group has no settings document yet.
func defaultSettings() Settings {
	return Settings{
		AntiSpamEnabled:   true,
		NSFWEnabled:       true,
		CrossGroupEnabled: true,
		WarnLimit:         3,
		Language:          "fa",
	}
}

// DefaultSettings is the exported form of defaultSettings, for callers (e.g.
// the /setup command) that need to explicitly persist the system defaults
// rather than just relying on Get's implicit fallback.
func DefaultSettings() Settings {
	return defaultSettings()
}
