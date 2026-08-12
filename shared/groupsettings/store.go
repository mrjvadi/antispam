package groupsettings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

func filtersFromDoc(m map[string]mongostore.FilterEntry) map[string]FilterEntry {
	if m == nil {
		return nil
	}
	out := make(map[string]FilterEntry, len(m))
	for k, v := range m {
		out[k] = FilterEntry{Content: v.Content, SetBy: v.SetBy, UpdatedAt: v.UpdatedAt}
	}
	return out
}

func filtersToDoc(m map[string]FilterEntry) map[string]mongostore.FilterEntry {
	if m == nil {
		return nil
	}
	out := make(map[string]mongostore.FilterEntry, len(m))
	for k, v := range m {
		out[k] = mongostore.FilterEntry{Content: v.Content, SetBy: v.SetBy, UpdatedAt: v.UpdatedAt}
	}
	return out
}

func rulePolicyFromDoc(d *mongostore.RulePolicyDoc) *RulePolicy {
	if d == nil {
		return nil
	}
	return &RulePolicy{
		EnabledBuiltinRules:    d.EnabledBuiltinRules,
		ActiveRuleSetID:        d.ActiveRuleSetID,
		ActiveRuleSetVersion:   d.ActiveRuleSetVersion,
		DisabledDynamicRuleIDs: d.DisabledDynamicRuleIDs,
		ShadowRuleIDs:          d.ShadowRuleIDs,
		AIEnabled:              d.AIEnabled,
		AIMode:                 d.AIMode,
		AIBudgetPerMinute:      d.AIBudgetPerMinute,
		ReviewThresholds:       d.ReviewThresholds,
	}
}

func rulePolicyToDoc(p *RulePolicy) *mongostore.RulePolicyDoc {
	if p == nil {
		return nil
	}
	return &mongostore.RulePolicyDoc{
		EnabledBuiltinRules:    p.EnabledBuiltinRules,
		ActiveRuleSetID:        p.ActiveRuleSetID,
		ActiveRuleSetVersion:   p.ActiveRuleSetVersion,
		DisabledDynamicRuleIDs: p.DisabledDynamicRuleIDs,
		ShadowRuleIDs:          p.ShadowRuleIDs,
		AIEnabled:              p.AIEnabled,
		AIMode:                 p.AIMode,
		AIBudgetPerMinute:      p.AIBudgetPerMinute,
		ReviewThresholds:       p.ReviewThresholds,
	}
}

// chatStatusFromDoc/chatStatusToDoc — see mongostore.ChatStatusDoc's doc
// comment: this pair, and the field wiring into settingsFromDoc/
// docFromSettings below, is a real bug fix (2026-08-07), not new
// functionality — ChatStatus previously round-tripped through nothing at
// all.
func chatStatusFromDoc(d *mongostore.ChatStatusDoc) *ChatStatus {
	if d == nil {
		return nil
	}
	return &ChatStatus{
		JoinByRequest:                d.JoinByRequest,
		HasVisibleHistory:            d.HasVisibleHistory,
		SlowModeDelay:                d.SlowModeDelay,
		HasAggressiveAntiSpamEnabled: d.HasAggressiveAntiSpamEnabled,
		UnrestrictBoostCount:         d.UnrestrictBoostCount,
		UpdatedAt:                    d.UpdatedAt,
	}
}

func chatStatusToDoc(c *ChatStatus) *mongostore.ChatStatusDoc {
	if c == nil {
		return nil
	}
	return &mongostore.ChatStatusDoc{
		JoinByRequest:                c.JoinByRequest,
		HasVisibleHistory:            c.HasVisibleHistory,
		SlowModeDelay:                c.SlowModeDelay,
		HasAggressiveAntiSpamEnabled: c.HasAggressiveAntiSpamEnabled,
		UnrestrictBoostCount:         c.UnrestrictBoostCount,
		UpdatedAt:                    c.UpdatedAt,
	}
}

// messageLifetimePolicyFromDoc/messageLifetimePolicyToDoc convert a single
// groupsettings.MessageLifetimePolicy <-> mongostore.MessageLifetimePolicyDoc
// (plan 015 Phase B item 3).
func messageLifetimePolicyFromDoc(d *mongostore.MessageLifetimePolicyDoc) *MessageLifetimePolicy {
	if d == nil {
		return nil
	}
	return &MessageLifetimePolicy{
		Mode:               MessageLifetimeMode(d.Mode),
		DeleteAfterSeconds: d.DeleteAfterSeconds,
		MaxDeferralSeconds: d.MaxDeferralSeconds,
	}
}

func messageLifetimePolicyToDoc(p *MessageLifetimePolicy) *mongostore.MessageLifetimePolicyDoc {
	if p == nil {
		return nil
	}
	return &mongostore.MessageLifetimePolicyDoc{
		Mode:               string(p.Mode),
		DeleteAfterSeconds: p.DeleteAfterSeconds,
		MaxDeferralSeconds: p.MaxDeferralSeconds,
	}
}

// messageLifetimeDocSchemaVersion stamps CurrentMessageLifetimeSchemaVersion
// only when the group has actually configured some MessageLifetime data —
// a group that never touches this feature keeps writing version 0 (absent),
// identical to every document written before this field existed, rather
// than every group's doc gaining a new nonzero field the moment any of them
// saves for an unrelated reason.
func messageLifetimeDocSchemaVersion(s Settings) int {
	if s.MessageLifetimeDefault == nil && len(s.MessageLifetimeSurfaces) == 0 {
		return 0
	}
	return CurrentMessageLifetimeSchemaVersion
}

// messageLifetimeSurfacesFromDoc/messageLifetimeSurfacesToDoc convert the
// per-surface policy map. A doc whose MessageLifetimeSchemaVersion doesn't
// match CurrentMessageLifetimeSchemaVersion is treated as "nothing
// configured" by the caller (see settingsFromDoc) rather than by this
// function — this function only ever sees a version its caller has already
// decided is safe to decode.
func messageLifetimeSurfacesFromDoc(m map[string]mongostore.MessageLifetimePolicyDoc) map[MessageSurface]MessageLifetimePolicy {
	if m == nil {
		return nil
	}
	out := make(map[MessageSurface]MessageLifetimePolicy, len(m))
	for k, v := range m {
		out[MessageSurface(k)] = MessageLifetimePolicy{
			Mode:               MessageLifetimeMode(v.Mode),
			DeleteAfterSeconds: v.DeleteAfterSeconds,
			MaxDeferralSeconds: v.MaxDeferralSeconds,
		}
	}
	return out
}

func messageLifetimeSurfacesToDoc(m map[MessageSurface]MessageLifetimePolicy) map[string]mongostore.MessageLifetimePolicyDoc {
	if m == nil {
		return nil
	}
	out := make(map[string]mongostore.MessageLifetimePolicyDoc, len(m))
	for k, v := range m {
		out[string(k)] = mongostore.MessageLifetimePolicyDoc{
			Mode:               string(v.Mode),
			DeleteAfterSeconds: v.DeleteAfterSeconds,
			MaxDeferralSeconds: v.MaxDeferralSeconds,
		}
	}
	return out
}

func exemptionsFromDoc(m map[string]mongostore.ExemptionEntry) map[string]ExemptionEntry {
	if m == nil {
		return nil
	}
	out := make(map[string]ExemptionEntry, len(m))
	for k, v := range m {
		out[k] = ExemptionEntry{AddedBy: v.AddedBy, Reason: v.Reason, CreatedAt: v.CreatedAt}
	}
	return out
}

func exemptionsToDoc(m map[string]ExemptionEntry) map[string]mongostore.ExemptionEntry {
	if m == nil {
		return nil
	}
	out := make(map[string]mongostore.ExemptionEntry, len(m))
	for k, v := range m {
		out[k] = mongostore.ExemptionEntry{AddedBy: v.AddedBy, Reason: v.Reason, CreatedAt: v.CreatedAt}
	}
	return out
}

func titlesFromDoc(m map[string]mongostore.TitleEntry) map[string]TitleEntry {
	if m == nil {
		return nil
	}
	out := make(map[string]TitleEntry, len(m))
	for k, v := range m {
		out[k] = TitleEntry{Title: v.Title, SetBy: v.SetBy, UpdatedAt: v.UpdatedAt}
	}
	return out
}

func titlesToDoc(m map[string]TitleEntry) map[string]mongostore.TitleEntry {
	if m == nil {
		return nil
	}
	out := make(map[string]mongostore.TitleEntry, len(m))
	for k, v := range m {
		out[k] = mongostore.TitleEntry{Title: v.Title, SetBy: v.SetBy, UpdatedAt: v.UpdatedAt}
	}
	return out
}

type Store struct {
	mongo *mongostore.Store
	redis *redisstore.Store
	ttl   time.Duration
	log   *logger.Logger
}

func New(mongo *mongostore.Store, redis *redisstore.Store, ttl time.Duration, log *logger.Logger) *Store {
	return &Store{mongo: mongo, redis: redis, ttl: ttl, log: log}
}

// Get returns a group's snapshot: a Redis hit refreshes the sliding TTL
// (activity-based retention) and returns immediately; a miss rebuilds from
// Mongo and repopulates the cache. Mongo failures are best-effort — this
// never blocks the caller, matching how the rest of this codebase treats
// Mongo (see message-analyzer's archiveViolations): log, return system
// defaults, let moderation continue.
func (s *Store) Get(ctx context.Context, groupID int64) (*Snapshot, error) {
	if raw, found, err := s.redis.GetRawGroupSettings(ctx, groupID, s.ttl); err == nil && found {
		var snap Snapshot
		if json.Unmarshal(raw, &snap) == nil {
			return &snap, nil
		}
	}
	return s.reload(ctx, groupID)
}

// reload always reads Mongo fresh (bypassing Redis), rebuilds the full
// snapshot, and refreshes the cache before returning.
func (s *Store) reload(ctx context.Context, groupID int64) (*Snapshot, error) {
	settingsDoc, found, err := s.mongo.GetGroupSettings(ctx, groupID)
	if err != nil {
		s.log.Warn("groupsettings: mongo read failed — using system defaults", logger.Int64("group_id", groupID), logger.Error(err))
		return &Snapshot{GroupID: groupID, Settings: defaultSettings()}, nil
	}

	settings := defaultSettings()
	version := int64(0)
	if found {
		settings = settingsFromDoc(*settingsDoc)
		version = settingsDoc.Version
	}

	adminDocs, err := s.mongo.GetGroupAdmins(ctx, groupID)
	if err != nil {
		s.log.Warn("groupsettings: mongo admin read failed — treating as no admins", logger.Int64("group_id", groupID), logger.Error(err))
		adminDocs = nil
	}

	snap := &Snapshot{
		GroupID:   groupID,
		Version:   version,
		Settings:  settings,
		Admins:    adminsFromDocs(adminDocs),
		UpdatedAt: time.Now().UTC(),
	}
	s.refreshCache(ctx, snap)
	return snap, nil
}

// UpdateSettings reads fresh from Mongo (never mutates a possibly-stale
// cached copy), applies mutate, saves with an incremented version, then
// immediately refreshes the Redis cache with the full new snapshot — not
// invalidate-then-reload, so the next message in the group sees the change
// with no extra round trip.
// maxUpdateSettingsRetries bounds UpdateSettings' optimistic-concurrency
// retry loop (plan 008 §6.1: writes must be version-aware so two admins
// changing the same group at once don't silently clobber each other).
// Each retry re-reads the latest version and re-applies mutate — safe to
// retry since mutate is expected to be a pure function of the current
// Settings, exactly like every existing caller's closure already is.
const maxUpdateSettingsRetries = 5

func (s *Store) UpdateSettings(ctx context.Context, groupID int64, mutate func(*Settings)) (*Snapshot, error) {
	for range maxUpdateSettingsRetries {
		settingsDoc, found, err := s.mongo.GetGroupSettings(ctx, groupID)
		if err != nil {
			return nil, err
		}

		settings := defaultSettings()
		version := int64(0)
		if found {
			settings = settingsFromDoc(*settingsDoc)
			version = settingsDoc.Version
		}

		mutate(&settings)

		if err := s.mongo.SaveGroupSettings(ctx, docFromSettings(groupID, settings, version+1), version); err != nil {
			if errors.Is(err, mongostore.ErrVersionConflict) {
				continue // another writer won this round — re-read and retry
			}
			return nil, err
		}
		return s.reload(ctx, groupID)
	}
	return nil, fmt.Errorf("groupsettings: too many concurrent update conflicts for group %d", groupID)
}

func (s *Store) refreshCache(ctx context.Context, snap *Snapshot) {
	b, err := json.Marshal(snap)
	if err != nil {
		return
	}
	if err := s.redis.SetRawGroupSettings(ctx, snap.GroupID, b, s.ttl); err != nil {
		s.log.Warn("groupsettings: redis cache refresh failed", logger.Int64("group_id", snap.GroupID), logger.Error(err))
	}
}

func settingsFromDoc(doc mongostore.GroupSettingsDoc) Settings {
	// A stored MessageLifetime shape this build doesn't recognize degrades
	// to "nothing configured" rather than being decoded and potentially
	// misread — see CurrentMessageLifetimeSchemaVersion's doc comment.
	// Version 0 (a doc written before this field existed at all) is
	// exactly the same "nothing configured" case, not an unknown version.
	lifetimeDefault := (*MessageLifetimePolicy)(nil)
	lifetimeSurfaces := map[MessageSurface]MessageLifetimePolicy(nil)
	lifetimeVersion := 0
	if doc.MessageLifetimeSchemaVersion == CurrentMessageLifetimeSchemaVersion {
		lifetimeDefault = messageLifetimePolicyFromDoc(doc.MessageLifetimeDefault)
		lifetimeSurfaces = messageLifetimeSurfacesFromDoc(doc.MessageLifetimeSurfaces)
		lifetimeVersion = doc.MessageLifetimeSchemaVersion
	}

	return Settings{
		AntiSpamEnabled:              doc.AntiSpamEnabled,
		NSFWEnabled:                  doc.NSFWEnabled,
		CrossGroupEnabled:            doc.CrossGroupEnabled,
		FloodMaxMsgs:                 doc.FloodMaxMsgs,
		FloodWindowSecs:              doc.FloodWindowSecs,
		MaxLinksAllowed:              doc.MaxLinksAllowed,
		WarnLimit:                    doc.WarnLimit,
		BlockForwarded:               doc.BlockForwarded,
		MaxHashtagsAllowed:           doc.MaxHashtagsAllowed,
		BlockInlineBots:              doc.BlockInlineBots,
		AutoDeleteSecs:               doc.AutoDeleteSecs,
		BlockFiles:                   doc.BlockFiles,
		BlockTelegramService:         doc.BlockTelegramService,
		BlockUnknownBots:             doc.BlockUnknownBots,
		BlockBotAdder:                doc.BlockBotAdder,
		BlockPublicCommands:          doc.BlockPublicCommands,
		WelcomeEnabled:               doc.WelcomeEnabled,
		Language:                     doc.Language,
		DryRunEnabled:                doc.DryRunEnabled,
		BanRevokeMessages:            doc.BanRevokeMessages,
		RulePolicy:                   rulePolicyFromDoc(doc.RulePolicy),
		Policies:                     doc.Policies,
		BlockPhoto:                   doc.BlockPhoto,
		BlockVideo:                   doc.BlockVideo,
		BlockGif:                     doc.BlockGif,
		BlockSticker:                 doc.BlockSticker,
		BlockVoice:                   doc.BlockVoice,
		BlockAudio:                   doc.BlockAudio,
		BlockVideoNote:               doc.BlockVideoNote,
		BlockPoll:                    doc.BlockPoll,
		BlockContact:                 doc.BlockContact,
		BlockLocation:                doc.BlockLocation,
		BlockDice:                    doc.BlockDice,
		BlockVenue:                   doc.BlockVenue,
		BlockGame:                    doc.BlockGame,
		BlockStory:                   doc.BlockStory,
		BlockGiveaway:                doc.BlockGiveaway,
		BlockChecklist:               doc.BlockChecklist,
		BlockCyrillic:                doc.BlockCyrillic,
		BlockEnglishText:             doc.BlockEnglishText,
		BlockPersianText:             doc.BlockPersianText,
		BlockZalgo:                   doc.BlockZalgo,
		BlockEmoji:                   doc.BlockEmoji,
		BlockMention:                 doc.BlockMention,
		BlockDuplicateMsg:            doc.BlockDuplicateMsg,
		MaxTextLength:                doc.MaxTextLength,
		CaptchaEnabled:               doc.CaptchaEnabled,
		CaptchaKickSecs:              doc.CaptchaKickSecs,
		CaptchaType:                  doc.CaptchaType,
		CaptchaMaxAttempts:           doc.CaptchaMaxAttempts,
		SkipVerifiedUsers:            doc.SkipVerifiedUsers,
		ForcedJoinChannel:            doc.ForcedJoinChannel,
		ForcedAddEnabled:             doc.ForcedAddEnabled,
		ForcedAddCount:               doc.ForcedAddCount,
		LogChannelID:                 doc.LogChannelID,
		EmergencyJoinPolicy:          doc.EmergencyJoinPolicy,
		EmergencyDefaultDurationSecs: doc.EmergencyDefaultDurationSecs,
		NightModeEnabled:             doc.NightModeEnabled,
		NightModeStartHour:           doc.NightModeStartHour,
		NightModeEndHour:             doc.NightModeEndHour,
		NightModeTimezone:            doc.NightModeTimezone,
		PointsEnabled:                doc.PointsEnabled,
		PointsPerMessage:             doc.PointsPerMessage,
		PointsCooldownSecs:           doc.PointsCooldownSecs,
		PointsPerLevel:               doc.PointsPerLevel,
		Filters:                      filtersFromDoc(doc.Filters),
		Exemptions:                   exemptionsFromDoc(doc.Exemptions),
		Titles:                       titlesFromDoc(doc.Titles),
		RulesTemplate:                messageTemplateFromDoc(doc.RulesTemplate),
		WelcomeTemplate:              messageTemplateFromDoc(doc.WelcomeTemplate),
		GoodbyeEnabled:               doc.GoodbyeEnabled,
		GoodbyeTemplate:              messageTemplateFromDoc(doc.GoodbyeTemplate),
		DisabledCommands:             doc.DisabledCommands,
		DeleteDisabledInvocations:    doc.DeleteDisabledInvocations,
		ChatStatus:                   chatStatusFromDoc(doc.ChatStatus),
		MessageLifetimeSchemaVersion: lifetimeVersion,
		MessageLifetimeDefault:       lifetimeDefault,
		MessageLifetimeSurfaces:      lifetimeSurfaces,
	}
}

func docFromSettings(groupID int64, s Settings, version int64) mongostore.GroupSettingsDoc {
	return mongostore.GroupSettingsDoc{
		GroupID:                      groupID,
		AntiSpamEnabled:              s.AntiSpamEnabled,
		NSFWEnabled:                  s.NSFWEnabled,
		CrossGroupEnabled:            s.CrossGroupEnabled,
		FloodMaxMsgs:                 s.FloodMaxMsgs,
		FloodWindowSecs:              s.FloodWindowSecs,
		MaxLinksAllowed:              s.MaxLinksAllowed,
		WarnLimit:                    s.WarnLimit,
		BlockForwarded:               s.BlockForwarded,
		MaxHashtagsAllowed:           s.MaxHashtagsAllowed,
		BlockInlineBots:              s.BlockInlineBots,
		AutoDeleteSecs:               s.AutoDeleteSecs,
		BlockFiles:                   s.BlockFiles,
		BlockTelegramService:         s.BlockTelegramService,
		BlockUnknownBots:             s.BlockUnknownBots,
		BlockBotAdder:                s.BlockBotAdder,
		BlockPublicCommands:          s.BlockPublicCommands,
		WelcomeEnabled:               s.WelcomeEnabled,
		Language:                     s.Language,
		DryRunEnabled:                s.DryRunEnabled,
		BanRevokeMessages:            s.BanRevokeMessages,
		RulePolicy:                   rulePolicyToDoc(s.RulePolicy),
		Policies:                     s.Policies,
		BlockPhoto:                   s.BlockPhoto,
		BlockVideo:                   s.BlockVideo,
		BlockGif:                     s.BlockGif,
		BlockSticker:                 s.BlockSticker,
		BlockVoice:                   s.BlockVoice,
		BlockAudio:                   s.BlockAudio,
		BlockVideoNote:               s.BlockVideoNote,
		BlockPoll:                    s.BlockPoll,
		BlockContact:                 s.BlockContact,
		BlockLocation:                s.BlockLocation,
		BlockDice:                    s.BlockDice,
		BlockVenue:                   s.BlockVenue,
		BlockGame:                    s.BlockGame,
		BlockStory:                   s.BlockStory,
		BlockGiveaway:                s.BlockGiveaway,
		BlockChecklist:               s.BlockChecklist,
		BlockCyrillic:                s.BlockCyrillic,
		BlockEnglishText:             s.BlockEnglishText,
		BlockPersianText:             s.BlockPersianText,
		BlockZalgo:                   s.BlockZalgo,
		BlockEmoji:                   s.BlockEmoji,
		BlockMention:                 s.BlockMention,
		BlockDuplicateMsg:            s.BlockDuplicateMsg,
		MaxTextLength:                s.MaxTextLength,
		CaptchaEnabled:               s.CaptchaEnabled,
		CaptchaKickSecs:              s.CaptchaKickSecs,
		CaptchaType:                  s.CaptchaType,
		CaptchaMaxAttempts:           s.CaptchaMaxAttempts,
		SkipVerifiedUsers:            s.SkipVerifiedUsers,
		ForcedJoinChannel:            s.ForcedJoinChannel,
		ForcedAddEnabled:             s.ForcedAddEnabled,
		ForcedAddCount:               s.ForcedAddCount,
		LogChannelID:                 s.LogChannelID,
		EmergencyJoinPolicy:          s.EmergencyJoinPolicy,
		EmergencyDefaultDurationSecs: s.EmergencyDefaultDurationSecs,
		NightModeEnabled:             s.NightModeEnabled,
		NightModeStartHour:           s.NightModeStartHour,
		NightModeEndHour:             s.NightModeEndHour,
		NightModeTimezone:            s.NightModeTimezone,
		PointsEnabled:                s.PointsEnabled,
		PointsPerMessage:             s.PointsPerMessage,
		PointsCooldownSecs:           s.PointsCooldownSecs,
		PointsPerLevel:               s.PointsPerLevel,
		Filters:                      filtersToDoc(s.Filters),
		Exemptions:                   exemptionsToDoc(s.Exemptions),
		Titles:                       titlesToDoc(s.Titles),
		RulesTemplate:                messageTemplateToDoc(s.RulesTemplate),
		WelcomeTemplate:              messageTemplateToDoc(s.WelcomeTemplate),
		GoodbyeEnabled:               s.GoodbyeEnabled,
		GoodbyeTemplate:              messageTemplateToDoc(s.GoodbyeTemplate),
		DisabledCommands:             s.DisabledCommands,
		DeleteDisabledInvocations:    s.DeleteDisabledInvocations,
		ChatStatus:                   chatStatusToDoc(s.ChatStatus),
		MessageLifetimeSchemaVersion: messageLifetimeDocSchemaVersion(s),
		MessageLifetimeDefault:       messageLifetimePolicyToDoc(s.MessageLifetimeDefault),
		MessageLifetimeSurfaces:      messageLifetimeSurfacesToDoc(s.MessageLifetimeSurfaces),
		Version:                      version,
	}
}

func messageTemplateFromDoc(d mongostore.MessageTemplateDoc) MessageTemplate {
	buttons := make([]TemplateButton, 0, len(d.Buttons))
	for _, b := range d.Buttons {
		buttons = append(buttons, TemplateButton{Text: b.Text, URL: b.URL})
	}
	return MessageTemplate{
		Text:            d.Text,
		MediaType:       d.MediaType,
		FileID:          d.FileID,
		Buttons:         buttons,
		DeleteAfterSecs: d.DeleteAfterSecs,
		SetBy:           d.SetBy,
		UpdatedAt:       d.UpdatedAt,
	}
}

func messageTemplateToDoc(t MessageTemplate) mongostore.MessageTemplateDoc {
	buttons := make([]mongostore.TemplateButtonDoc, 0, len(t.Buttons))
	for _, b := range t.Buttons {
		buttons = append(buttons, mongostore.TemplateButtonDoc{Text: b.Text, URL: b.URL})
	}
	return mongostore.MessageTemplateDoc{
		Text:            t.Text,
		MediaType:       t.MediaType,
		FileID:          t.FileID,
		Buttons:         buttons,
		DeleteAfterSecs: t.DeleteAfterSecs,
		SetBy:           t.SetBy,
		UpdatedAt:       t.UpdatedAt,
	}
}

func adminsFromDocs(docs []mongostore.GroupAdminEntry) []Admin {
	admins := make([]Admin, 0, len(docs))
	for _, d := range docs {
		admins = append(admins, Admin{
			UserID:      d.UserID,
			Permissions: d.Permissions,
			Source:      d.Source,
			ExpiresAt:   d.ExpiresAt,
		})
	}
	return admins
}
