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

	AntiSpamEnabled   bool `bson:"anti_spam_enabled"`
	NSFWEnabled       bool `bson:"nsfw_scan_enabled"`
	CrossGroupEnabled bool `bson:"cross_group_enabled"`
	FloodMaxMsgs      *int `bson:"flood_max_msgs,omitempty"`
	FloodWindowSecs   *int `bson:"flood_window_secs,omitempty"`
	MaxLinksAllowed   *int `bson:"max_links_allowed,omitempty"`
	WarnLimit         int  `bson:"warn_limit"`

	BlockForwarded     bool `bson:"block_forwarded"`
	MaxHashtagsAllowed *int `bson:"max_hashtags_allowed,omitempty"`
	BlockInlineBots    bool `bson:"block_inline_bots"`
	AutoDeleteSecs     *int `bson:"auto_delete_secs,omitempty"`

	BlockFiles           bool                                   `bson:"block_files"`
	BlockTelegramService bool                                   `bson:"block_telegram_service"`
	BlockUnknownBots     bool                                   `bson:"block_unknown_bots"`
	BlockBotAdder        bool                                   `bson:"block_bot_adder"`
	BlockPublicCommands  bool                                   `bson:"block_public_commands"`
	WelcomeEnabled       bool                                   `bson:"welcome_enabled"`
	Language             string                                 `bson:"language,omitempty"`
	DryRunEnabled        bool                                   `bson:"dry_run_enabled,omitempty"`
	BanRevokeMessages    *bool                                  `bson:"ban_revoke_messages,omitempty"`
	RulePolicy           *RulePolicyDoc                         `bson:"rule_policy,omitempty"`
	Policies             map[models.PolicyKey]models.PolicySpec `bson:"policies,omitempty"`

	BlockPhoto     bool `bson:"block_photo,omitempty"`
	BlockVideo     bool `bson:"block_video,omitempty"`
	BlockGif       bool `bson:"block_gif,omitempty"`
	BlockSticker   bool `bson:"block_sticker,omitempty"`
	BlockVoice     bool `bson:"block_voice,omitempty"`
	BlockAudio     bool `bson:"block_audio,omitempty"`
	BlockVideoNote bool `bson:"block_video_note,omitempty"`
	BlockPoll      bool `bson:"block_poll,omitempty"`
	BlockContact   bool `bson:"block_contact,omitempty"`
	BlockLocation  bool `bson:"block_location,omitempty"`

	BlockDice      bool `bson:"block_dice,omitempty"`
	BlockVenue     bool `bson:"block_venue,omitempty"`
	BlockGame      bool `bson:"block_game,omitempty"`
	BlockStory     bool `bson:"block_story,omitempty"`
	BlockGiveaway  bool `bson:"block_giveaway,omitempty"`
	BlockChecklist bool `bson:"block_checklist,omitempty"`

	BlockCyrillic     bool `bson:"block_cyrillic,omitempty"`
	BlockEnglishText  bool `bson:"block_english_text,omitempty"`
	BlockPersianText  bool `bson:"block_persian_text,omitempty"`
	BlockZalgo        bool `bson:"block_zalgo,omitempty"`
	BlockEmoji        bool `bson:"block_emoji,omitempty"`
	BlockMention      bool `bson:"block_mention,omitempty"`
	BlockDuplicateMsg bool `bson:"block_duplicate_msg,omitempty"`
	MaxTextLength     *int `bson:"max_text_length,omitempty"`

	CaptchaEnabled     bool   `bson:"captcha_enabled,omitempty"`
	CaptchaKickSecs    *int   `bson:"captcha_kick_secs,omitempty"`
	CaptchaType        string `bson:"captcha_type,omitempty"`
	CaptchaMaxAttempts *int   `bson:"captcha_max_attempts,omitempty"`
	SkipVerifiedUsers  bool   `bson:"skip_verified_users,omitempty"`
	ForcedJoinChannel  string `bson:"forced_join_channel,omitempty"`
	ForcedAddEnabled   bool   `bson:"forced_add_enabled,omitempty"`
	ForcedAddCount     int    `bson:"forced_add_count,omitempty"`
	LogChannelID       int64  `bson:"log_channel_id,omitempty"`

	EmergencyJoinPolicy          string `bson:"emergency_join_policy,omitempty"`
	EmergencyDefaultDurationSecs *int   `bson:"emergency_default_duration_secs,omitempty"`

	NightModeEnabled   bool   `bson:"night_mode_enabled,omitempty"`
	NightModeStartHour int    `bson:"night_mode_start_hour,omitempty"`
	NightModeEndHour   int    `bson:"night_mode_end_hour,omitempty"`
	NightModeTimezone  string `bson:"night_mode_timezone,omitempty"`

	PointsEnabled      bool `bson:"points_enabled,omitempty"`
	PointsPerMessage   int  `bson:"points_per_message,omitempty"`
	PointsCooldownSecs int  `bson:"points_cooldown_secs,omitempty"`
	PointsPerLevel     int  `bson:"points_per_level,omitempty"`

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
	Filters    map[string]FilterEntry    `bson:"filters,omitempty"`
	Exemptions map[string]ExemptionEntry `bson:"exemptions,omitempty"`
	Titles     map[string]TitleEntry     `bson:"titles,omitempty"`

	// RulesTemplate/WelcomeTemplate/GoodbyeTemplate/GoodbyeEnabled — see
	// groupsettings.MessageTemplate for sizing/scope notes.
	RulesTemplate   MessageTemplateDoc `bson:"rules_template,omitempty"`
	WelcomeTemplate MessageTemplateDoc `bson:"welcome_template,omitempty"`
	GoodbyeEnabled  bool               `bson:"goodbye_enabled,omitempty"`
	GoodbyeTemplate MessageTemplateDoc `bson:"goodbye_template,omitempty"`

	// DisabledCommands/DeleteDisabledInvocations — see
	// groupsettings.Settings for the full rationale.
	DisabledCommands          []string `bson:"disabled_commands,omitempty"`
	DeleteDisabledInvocations bool     `bson:"delete_disabled_invocations,omitempty"`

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

// FilterEntry is one auto-reply trigger→content pair (Rose's filters /
// DigiAnti's کلمات فیلتر) — unlike a note (manual /get retrieval), a
// filter fires automatically whenever its trigger appears anywhere in an
// incoming message. Matching is case-insensitive substring — the trigger
// itself (the map key in GroupSettingsDoc.Filters) is stored lowercase.
type FilterEntry struct {
	Content   string    `bson:"content"`
	SetBy     int64     `bson:"set_by"`
	UpdatedAt time.Time `bson:"updated_at"`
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
