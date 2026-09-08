package mongostore

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"github.com/mrjvadi/antispamV2/shared/models"
)

const groupSettingsCollection = "group_settings"

// GroupSettingsDoc is the durable, per-group configuration record — the
// source of truth shared/groupsettings caches in Redis. mongostore only
// knows "found or not found"; system defaults for an unconfigured group are
// shared/groupsettings's responsibility, not this package's.
type GroupSettingsDoc struct {
	GroupID int64 `bson:"_id"`

	AntiSpamEnabled   bool   `bson:"anti_spam_enabled"`
	NSFWEnabled       bool   `bson:"nsfw_scan_enabled"`
	CrossGroupEnabled bool   `bson:"cross_group_enabled"`
	FloodMaxMsgs      *int   `bson:"flood_max_msgs,omitempty"`
	FloodWindowSecs   *int   `bson:"flood_window_secs,omitempty"`
	MaxLinksAllowed   *int   `bson:"max_links_allowed,omitempty"`
	WarnLimit         int    `bson:"warn_limit"`
	WarnLimitAction   string `bson:"warn_limit_action,omitempty"`
	WarnLimitDuration int64  `bson:"warn_limit_duration,omitempty"`

	BlockForwarded      bool `bson:"block_forwarded"`
	MaxHashtagsAllowed  *int `bson:"max_hashtags_allowed,omitempty"`
	BlockInlineBots     bool `bson:"block_inline_bots"`
	AutoDeleteSecs      *int `bson:"auto_delete_secs,omitempty"`
	BotMessageDedupSecs *int `bson:"bot_message_dedup_secs,omitempty"`
	CommandCleanupSecs  *int `bson:"command_cleanup_secs,omitempty"`

	BlockFiles           bool `bson:"block_files"`
	BlockTelegramService bool `bson:"block_telegram_service"`
	BlockUnknownBots     bool `bson:"block_unknown_bots"`
	BlockBotAdder        bool `bson:"block_bot_adder"`
	BlockPublicCommands  bool `bson:"block_public_commands"`
	WelcomeEnabled       bool `bson:"welcome_enabled"`
	BlockTabchi          bool `bson:"block_tabchi"`
	ShareGlobalPatterns  bool `bson:"share_global_patterns"`
	TabchiHoneypot       bool `bson:"tabchi_honeypot"`
	// AntiBetrayalEnabled/AntiBetrayalWindowMinutes/AntiBetrayalMaxActions
	// (plan 090) — see groupsettings.Settings's own fields of the same
	// name.
	AntiBetrayalEnabled       bool                                   `bson:"anti_betrayal_enabled"`
	AntiBetrayalWindowMinutes int                                    `bson:"anti_betrayal_window_minutes"`
	AntiBetrayalMaxActions    int                                    `bson:"anti_betrayal_max_actions"`
	Language                  string                                 `bson:"language"`
	DryRunEnabled             bool                                   `bson:"dry_run_enabled"`
	BanRevokeMessages         *bool                                  `bson:"ban_revoke_messages,omitempty"`
	RulePolicy                *RulePolicyDoc                         `bson:"rule_policy,omitempty"`
	Policies                  map[models.PolicyKey]models.PolicySpec `bson:"policies,omitempty"`
	// TopicOverrides (2026-08-18) — see groupsettings.Settings's own field
	// of the same name.
	TopicOverrides map[int64]map[string]bool `bson:"topic_overrides,omitempty"`
	// AppVersion (2026-08-18) — see groupsettings.Settings's own field of
	// the same name. omitempty here: a document written by pre-migration
	// code simply lacks this key, which decodes as the Go zero value (0),
	// != CurrentAppVersion — exactly the "needs a backfill" signal
	// Store.Get is looking for, no special-casing required.
	AppVersion int `bson:"app_version,omitempty"`

	// Every plain bool/int/string field below deliberately dropped
	// `omitempty` 2026-08-13, at the user's direct request ("توی نصب
	// اولیه باید همه‌ی چیزایی که داخل سورس داریم رو داخل دیتابیس ذخیره
	// کنی" — /setup should persist everything defined in the source, not
	// just a curated subset) — a `false`/`0` value now round-trips
	// explicitly present in the document instead of being silently
	// omitted, so inspecting group_settings directly shows every
	// setting's real current state. Read-side behavior is unchanged
	// (settingsFromDoc already treated "key absent" and "key present as
	// the zero value" identically); this only affects what's visible on
	// a raw Mongo read and what /setup now writes (see
	// cmdhandler.handleSetupCommand). Pointer fields (nil = "unset," a
	// genuine three-state meaning
	// distinct from any concrete value) and map/nested-struct fields
	// (empty = "nothing configured," already correctly represented by
	// absence) keep `omitempty` — those aren't the same class of gap.
	BlockPhoto     bool `bson:"block_photo"`
	BlockVideo     bool `bson:"block_video"`
	BlockGif       bool `bson:"block_gif"`
	BlockSticker   bool `bson:"block_sticker"`
	BlockVoice     bool `bson:"block_voice"`
	BlockAudio     bool `bson:"block_audio"`
	BlockVideoNote bool `bson:"block_video_note"`
	BlockPoll      bool `bson:"block_poll"`
	BlockContact   bool `bson:"block_contact"`
	BlockLocation  bool `bson:"block_location"`

	BlockDice      bool `bson:"block_dice"`
	BlockVenue     bool `bson:"block_venue"`
	BlockGame      bool `bson:"block_game"`
	BlockStory     bool `bson:"block_story"`
	BlockGiveaway  bool `bson:"block_giveaway"`
	BlockChecklist bool `bson:"block_checklist"`

	// Plan 089 Phase 1 — see groupsettings.Settings's own fields of the same
	// name for the full rationale.
	BlockPin bool `bson:"block_pin"`
	// 2026-08-18 — see groupsettings.Settings's own fields of the same name.
	BlockJoinViaLink     bool `bson:"block_join_via_link"`
	BlockMemberAdded     bool `bson:"block_member_added"`
	BlockVideoChat       bool `bson:"block_video_chat"`
	BlockCommunity       bool `bson:"block_community"`
	BlockSpoiler         bool `bson:"block_spoiler"`
	BlockAnimatedSticker bool `bson:"block_animated_sticker"`
	BlockEditedMessage   bool `bson:"block_edited_message"`
	BlockEditedMedia     bool `bson:"block_edited_media"`
	BlockReply           bool `bson:"block_reply"`
	BlockExternalReply   bool `bson:"block_external_reply"`

	// Plan 089 Phase 2 — see groupsettings.Settings's own fields of the
	// same name for the full rationale.
	BlockGuestBot       bool `bson:"block_guest_bot"`
	BlockAnonymousAdmin bool `bson:"block_anonymous_admin"`
	BlockPlainText      bool `bson:"block_plain_text"`
	BlockNumbers        bool `bson:"block_numbers"`
	BlockCode           bool `bson:"block_code"`
	BlockBold           bool `bson:"block_bold"`
	BlockItalic         bool `bson:"block_italic"`
	BlockHyperlink      bool `bson:"block_hyperlink"`
	BlockPhone          bool `bson:"block_phone"`
	BlockEmail          bool `bson:"block_email"`

	BlockCyrillic     bool `bson:"block_cyrillic"`
	BlockEnglishText  bool `bson:"block_english_text"`
	BlockPersianText  bool `bson:"block_persian_text"`
	BlockZalgo        bool `bson:"block_zalgo"`
	BlockEmoji        bool `bson:"block_emoji"`
	BlockMention      bool `bson:"block_mention"`
	BlockDuplicateMsg bool `bson:"block_duplicate_msg"`
	// BlockProfanity — plan 089 Phase 0, see groupsettings.Settings's own
	// field of the same name (pointer: nil means unset/defaults-enabled).
	BlockProfanity *bool `bson:"block_profanity,omitempty"`
	MaxTextLength  *int  `bson:"max_text_length,omitempty"`
	// MinTextLength — 2026-09-03, see groupsettings.Settings's own field of
	// the same name (pointer: nil means the minimum-length check is off,
	// and there is no system default to fall back to).
	MinTextLength *int `bson:"min_text_length,omitempty"`

	CaptchaEnabled     bool   `bson:"captcha_enabled"`
	CaptchaKickSecs    *int   `bson:"captcha_kick_secs,omitempty"`
	CaptchaType        string `bson:"captcha_type,omitempty"`
	CaptchaMaxAttempts *int   `bson:"captcha_max_attempts,omitempty"`
	SkipVerifiedUsers  bool   `bson:"skip_verified_users"`
	ForcedJoinChannel  string `bson:"forced_join_channel,omitempty"`
	ForcedAddEnabled   bool   `bson:"forced_add_enabled"`
	ForcedAddCount     int    `bson:"forced_add_count"`
	LogChannelID       int64  `bson:"log_channel_id,omitempty"`

	// Report Violation (گزارش تخلف, 2026-09-03) — see groupsettings.Settings's
	// own fields of the same names for why the first two are pointers
	// (nil = keep the group's already-live «گزارش» behavior) and the third
	// is a plain, off-by-default bool (genuinely new behavior).
	ReportEnabled     *bool `bson:"report_enabled,omitempty"`
	ReportTagAdmins   *bool `bson:"report_tag_admins,omitempty"`
	ReportNotifyOwner bool  `bson:"report_notify_owner"`

	EmergencyJoinPolicy          string `bson:"emergency_join_policy,omitempty"`
	EmergencyDefaultDurationSecs *int   `bson:"emergency_default_duration_secs,omitempty"`

	NightModeEnabled   bool   `bson:"night_mode_enabled"`
	NightModeStartHour int    `bson:"night_mode_start_hour"`
	NightModeEndHour   int    `bson:"night_mode_end_hour"`
	NightModeTimezone  string `bson:"night_mode_timezone,omitempty"`

	// GroupCleanupHours/Timezone/LastMessageID — 2026-09-03, see
	// groupsettings.Settings's own fields of the same name. Nil/empty
	// Hours is the feature's off switch; LastMessageID 0 means "no
	// cleanup boundary established yet" and must never be treated as a
	// valid message ID to delete from.
	GroupCleanupHours         []int  `bson:"group_cleanup_hours,omitempty"`
	GroupCleanupTimezone      string `bson:"group_cleanup_timezone,omitempty"`
	GroupCleanupLastMessageID int64  `bson:"group_cleanup_last_message_id,omitempty"`

	PointsEnabled      bool `bson:"points_enabled"`
	PointsPerMessage   int  `bson:"points_per_message"`
	PointsCooldownSecs int  `bson:"points_cooldown_secs"`
	PointsPerLevel     int  `bson:"points_per_level"`

	// Filters/Exemptions/Titles: folded into this same document at the
	// user's request ("همشون رو داخل یه چیزی می‌ذاریم... با یه ریکوئست
	// کل اطلاعات یه گروه رو می‌تونیم بگیریم") — prog.md §15.2's own
	// suggested group_settings schema already lists "filters": {} as a
	// field here, not a separate collection; exemptions/titles follow the
	// same reasoning (small, bounded, per-group config, not unbounded
	// content — unlike notes, which stay their own collection). Map key
	// is the trigger (already a string) for Filters, and
	// strconv.FormatInt(userID, 10) for Exemptions/Titles — Mongo/BSON
	// field names are strings, not int64, so this is the natural map key
	// shape.
	Filters      map[string]FilterEntry    `bson:"filters,omitempty"`
	MediaFilters []MediaFilterEntry        `bson:"media_filters,omitempty"`
	Exemptions   map[string]ExemptionEntry `bson:"exemptions,omitempty"`
	Titles       map[string]TitleEntry     `bson:"titles,omitempty"`
	// VIPs — plan 089 Phase 2, see groupsettings.VIPEntry's own doc comment.
	VIPs map[string]VIPEntry `bson:"vips,omitempty"`

	// RulesTemplate/WelcomeTemplate/GoodbyeTemplate/GoodbyeEnabled — see
	// groupsettings.MessageTemplate for sizing/scope notes.
	RulesTemplate   MessageTemplateDoc `bson:"rules_template,omitempty"`
	WelcomeTemplate MessageTemplateDoc `bson:"welcome_template,omitempty"`
	GoodbyeEnabled  bool               `bson:"goodbye_enabled"`
	GoodbyeTemplate MessageTemplateDoc `bson:"goodbye_template,omitempty"`

	// DisabledCommands/DeleteDisabledInvocations — see
	// groupsettings.Settings for the full rationale. DisabledCommands
	// keeps omitempty (a nil vs. empty-but-present slice carries no
	// distinct meaning here — "no commands disabled" is correctly
	// absence either way).
	DisabledCommands          []string `bson:"disabled_commands,omitempty"`
	DeleteDisabledInvocations bool     `bson:"delete_disabled_invocations"`

	// AllowedUsernames/AllowedForwardSources/TempMediaSecs — plan 089
	// Phase 2, see groupsettings.Settings's own fields of the same name.
	AllowedUsernames      []string `bson:"allowed_usernames,omitempty"`
	AllowedForwardSources []string `bson:"allowed_forward_sources,omitempty"`
	AllowedDomains        []string `bson:"allowed_domains,omitempty"`
	TempMediaSecs         *int     `bson:"temp_media_secs,omitempty"`

	// BlockForwardedChannel/BlockForwardedUser (2026-08-29 redesign) — see
	// groupsettings.Settings' own doc comment on these two for the full
	// rationale (replaces the same day's short-lived ForwardLockMode
	// string field — a document holding a stale "forward_lock_mode" key
	// from that window is simply never read again, harmless orphan data).
	BlockForwardedChannel bool `bson:"block_forwarded_channel,omitempty"`
	BlockForwardedUser    bool `bson:"block_forwarded_user,omitempty"`

	// ChatStatus (Plan 017 Phase B sub-step 2 — plan 050) — see
	// groupsettings.Settings.ChatStatus for the full rationale. Found
	// missing from this doc/from settingsFromDoc/docFromSettings while
	// wiring the MessageLifetime* fields below (2026-08-07): the sweep
	// wrote it onto an in-memory Settings value via UpdateSettings, but
	// since neither this field nor a converter existed, the Mongo save
	// silently dropped it and the immediately-following reload (which
	// reads back from Mongo) discarded it again — the whole ChatStatus
	// feature was a no-op past a single in-memory mutation. Fixed here,
	// not filed as a follow-up, since the fix is the same shape as the
	// MessageLifetime wiring already being added in this same change.
	ChatStatus *ChatStatusDoc `bson:"chat_status,omitempty"`

	// MessageLifetime* (Plan 015 Phase B item 3) — see
	// groupsettings.Settings's own fields of the same name for the full
	// rationale. Schema-versioned so a future shape change is detectable
	// rather than silently misread.
	MessageLifetimeSchemaVersion int                                 `bson:"message_lifetime_schema_version,omitempty"`
	MessageLifetimeDefault       *MessageLifetimePolicyDoc           `bson:"message_lifetime_default,omitempty"`
	MessageLifetimeSurfaces      map[string]MessageLifetimePolicyDoc `bson:"message_lifetime_surfaces,omitempty"`

	Version   int64     `bson:"version"`
	UpdatedAt time.Time `bson:"updated_at"`
}

// MessageLifetimePolicyDoc mirrors groupsettings.MessageLifetimePolicy for
// Mongo storage — see that type for the full field-by-field rationale.
type MessageLifetimePolicyDoc struct {
	Mode               string `bson:"mode"`
	DeleteAfterSeconds *int   `bson:"delete_after_seconds,omitempty"`
	MaxDeferralSeconds *int   `bson:"max_deferral_seconds,omitempty"`
}

// ChatStatusDoc mirrors groupsettings.ChatStatus for Mongo storage — see
// that type for the full field-by-field rationale.
type ChatStatusDoc struct {
	JoinByRequest                bool  `bson:"join_by_request,omitempty"`
	HasVisibleHistory            bool  `bson:"has_visible_history,omitempty"`
	SlowModeDelay                int   `bson:"slow_mode_delay,omitempty"`
	HasAggressiveAntiSpamEnabled bool  `bson:"has_aggressive_anti_spam_enabled,omitempty"`
	UnrestrictBoostCount         int   `bson:"unrestrict_boost_count,omitempty"`
	UpdatedAt                    int64 `bson:"updated_at,omitempty"`
	// Permissions — see groupsettings.ChatPermissionsSnapshot's own doc
	// comment. Wired through here deliberately, in the same commit as the
	// field itself: this exact struct already carries one documented
	// scar (2026-08-07) from a field existing on groupsettings.ChatStatus
	// with no Mongo-side mirror, silently discarding every write.
	Permissions *ChatPermissionsSnapshotDoc `bson:"permissions,omitempty"`
}

// ChatPermissionsSnapshotDoc mirrors groupsettings.ChatPermissionsSnapshot
// for Mongo storage.
type ChatPermissionsSnapshotDoc struct {
	CanSendMessages       bool `bson:"can_send_messages"`
	CanSendAudios         bool `bson:"can_send_audios"`
	CanSendDocuments      bool `bson:"can_send_documents"`
	CanSendPhotos         bool `bson:"can_send_photos"`
	CanSendVideos         bool `bson:"can_send_videos"`
	CanSendVideoNotes     bool `bson:"can_send_video_notes"`
	CanSendVoiceNotes     bool `bson:"can_send_voice_notes"`
	CanSendPolls          bool `bson:"can_send_polls"`
	CanSendOtherMessages  bool `bson:"can_send_other_messages"`
	CanAddWebPagePreviews bool `bson:"can_add_web_page_previews"`
	CanChangeInfo         bool `bson:"can_change_info"`
	CanInviteUsers        bool `bson:"can_invite_users"`
	CanPinMessages        bool `bson:"can_pin_messages"`
	CanManageTopics       bool `bson:"can_manage_topics"`
	CanEditTag            bool `bson:"can_edit_tag"`
	CanReactToMessages    bool `bson:"can_react_to_messages"`
}

// MessageTemplateDoc mirrors groupsettings.MessageTemplate for Mongo
// storage — see that type for the full field-by-field rationale.
type MessageTemplateDoc struct {
	Text            string              `bson:"text,omitempty"`
	MediaType       string              `bson:"media_type,omitempty"`
	FileID          string              `bson:"file_id,omitempty"`
	Buttons         []TemplateButtonDoc `bson:"buttons,omitempty"`
	DeleteAfterSecs *int                `bson:"delete_after_secs,omitempty"`
	SetBy           int64               `bson:"set_by,omitempty"`
	UpdatedAt       time.Time           `bson:"updated_at,omitempty"`
}

// TemplateButtonDoc mirrors groupsettings.TemplateButton.
type TemplateButtonDoc struct {
	Text string `bson:"text"`
	URL  string `bson:"url"`
}

// RulePolicyDoc mirrors groupsettings.RulePolicy (plan 009 §15.1, plan
// 023 Phase E) — no reader exists yet, see that type's own doc comment.
type RulePolicyDoc struct {
	EnabledBuiltinRules    []string           `bson:"enabled_builtin_rules,omitempty"`
	ActiveRuleSetID        string             `bson:"active_rule_set_id,omitempty"`
	ActiveRuleSetVersion   int                `bson:"active_rule_set_version,omitempty"`
	DisabledDynamicRuleIDs []string           `bson:"disabled_dynamic_rule_ids,omitempty"`
	ShadowRuleIDs          []string           `bson:"shadow_rule_ids,omitempty"`
	AIEnabled              bool               `bson:"ai_enabled,omitempty"`
	AIMode                 string             `bson:"ai_mode,omitempty"`
	AIBudgetPerMinute      int                `bson:"ai_budget_per_minute,omitempty"`
	ReviewThresholds       map[string]float64 `bson:"review_thresholds,omitempty"`
}

// FilterEntry is one blocked word/phrase (DigiAnti's کلمات فیلتر) — unlike
// a note (manual /get retrieval), a filter fires automatically whenever
// its trigger appears anywhere in an incoming message, deleting it.
// Matching is case-insensitive substring — the trigger itself (the map
// key in GroupSettingsDoc.Filters) is stored lowercase. Deliberately not
// an auto-reply (see groupsettings.FilterEntry's own doc comment for why
// that was the original, incorrect design).
type FilterEntry struct {
	SetBy     int64     `bson:"set_by"`
	UpdatedAt time.Time `bson:"updated_at"`
}

type MediaFilterEntry struct {
	FileUniqueID string    `bson:"file_unique_id"`
	MediaType    string    `bson:"media_type"`
	SetBy        int64     `bson:"set_by"`
	UpdatedAt    time.Time `bson:"updated_at"`
}

// ExemptionEntry is one user's exemption ("معاف") in a group — Rose's
// Approvals / DigiAnti's معاف list: a trust tier lighter than admin that
// makes a user immune to message-analyzer's automated Rule Engine actions
// without granting any actual moderation power.
type ExemptionEntry struct {
	AddedBy   int64     `bson:"added_by"`
	Reason    string    `bson:"reason,omitempty"`
	CreatedAt time.Time `bson:"created_at"`
}

// VIPEntry — plan 089 Phase 2, see groupsettings.VIPEntry's own doc
// comment for why this is a separate list from ExemptionEntry.
type VIPEntry struct {
	AddedBy   int64     `bson:"added_by"`
	Reason    string    `bson:"reason,omitempty"`
	CreatedAt time.Time `bson:"created_at"`
}

// TitleEntry is one admin-set custom title/nickname for a user in a group
// (shown in /info's "لقب کاربر" — a manual label, distinct from the
// user's own Telegram first/last name).
type TitleEntry struct {
	Title     string    `bson:"title"`
	SetBy     int64     `bson:"set_by"`
	UpdatedAt time.Time `bson:"updated_at"`
}

// GetGroupSettings returns the group's settings document and whether it was
// found. A group with no document yet is a normal state, not an error.
func (s *Store) GetGroupSettings(ctx context.Context, groupID int64) (*GroupSettingsDoc, bool, error) {
	var doc GroupSettingsDoc
	err := s.db.Collection(groupSettingsCollection).FindOne(ctx, bson.M{"_id": groupID}).Decode(&doc)
	if err == mongo.ErrNoDocuments {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &doc, true, nil
}

// ListGroupIDs returns every group that has ever had a settings document
// saved (i.e. every group /setup has run in) — the super-admin panel's
// group picker source, since unlike GetAdminGroups it isn't scoped to any
// one Telegram user's own admin membership.
func (s *Store) ListGroupIDs(ctx context.Context) ([]int64, error) {
	cur, err := s.db.Collection(groupSettingsCollection).Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{"_id": 1}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	var ids []int64
	for cur.Next(ctx) {
		var doc struct {
			GroupID int64 `bson:"_id"`
		}
		if err := cur.Decode(&doc); err != nil {
			return nil, err
		}
		ids = append(ids, doc.GroupID)
	}
	return ids, cur.Err()
}

// SaveGroupSettings upserts the full settings document for a group.
// ErrVersionConflict means SaveGroupSettings' expectedVersion no longer
// matches the stored document — another writer updated it first (plan 008
// §6.1: "writeها باید version-aware باشند تا دو admin هم‌زمان تنظیمات
// یکدیگر را overwrite نکنند"). Callers (groupsettings.Store.UpdateSettings)
// re-read, re-apply their mutation, and retry rather than silently
// clobbering the concurrent write — the failure mode this replaces was a
// bare `ReplaceOne` with no version check at all.
var ErrVersionConflict = errors.New("mongostore: group settings version conflict")

// SaveGroupSettings replaces the group's settings document, but only if it
// is still at expectedVersion (0 for "must not exist yet"). Returns
// ErrVersionConflict if another writer changed it first.
func (s *Store) SaveGroupSettings(ctx context.Context, doc GroupSettingsDoc, expectedVersion int64) error {
	doc.UpdatedAt = time.Now().UTC()
	coll := s.db.Collection(groupSettingsCollection)

	if expectedVersion == 0 {
		_, err := coll.InsertOne(ctx, doc)
		if mongo.IsDuplicateKeyError(err) {
			return ErrVersionConflict
		}
		return err
	}

	res, err := coll.ReplaceOne(ctx, bson.M{"_id": doc.GroupID, "version": expectedVersion}, doc)
	if err != nil {
		return err
	}
	if res.MatchedCount == 0 {
		return ErrVersionConflict
	}
	return nil
}
