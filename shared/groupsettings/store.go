package groupsettings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

func filtersFromDoc(m map[string]mongostore.FilterEntry) map[string]FilterEntry {
	if m == nil {
		return nil
	}
	out := make(map[string]FilterEntry, len(m))
	for k, v := range m {
		out[k] = FilterEntry{SetBy: v.SetBy, UpdatedAt: v.UpdatedAt}
	}
	return out
}

func filtersToDoc(m map[string]FilterEntry) map[string]mongostore.FilterEntry {
	if m == nil {
		return nil
	}
	out := make(map[string]mongostore.FilterEntry, len(m))
	for k, v := range m {
		out[k] = mongostore.FilterEntry{SetBy: v.SetBy, UpdatedAt: v.UpdatedAt}
	}
	return out
}

func mediaFiltersFromDoc(m []mongostore.MediaFilterEntry) map[string]MediaFilterEntry {
	if m == nil {
		return nil
	}
	out := make(map[string]MediaFilterEntry, len(m))
	for _, v := range m {
		if v.FileUniqueID != "" {
			out[v.FileUniqueID] = MediaFilterEntry{MediaType: v.MediaType, SetBy: v.SetBy, UpdatedAt: v.UpdatedAt}
		}
	}
	return out
}

func mediaFiltersToDoc(m map[string]MediaFilterEntry) []mongostore.MediaFilterEntry {
	if m == nil {
		return nil
	}
	out := make([]mongostore.MediaFilterEntry, 0, len(m))
	for k, v := range m {
		out = append(out, mongostore.MediaFilterEntry{FileUniqueID: k, MediaType: v.MediaType, SetBy: v.SetBy, UpdatedAt: v.UpdatedAt})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FileUniqueID < out[j].FileUniqueID })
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
func chatPermissionsSnapshotFromDoc(d *mongostore.ChatPermissionsSnapshotDoc) *ChatPermissionsSnapshot {
	if d == nil {
		return nil
	}
	return &ChatPermissionsSnapshot{
		CanSendMessages:       d.CanSendMessages,
		CanSendAudios:         d.CanSendAudios,
		CanSendDocuments:      d.CanSendDocuments,
		CanSendPhotos:         d.CanSendPhotos,
		CanSendVideos:         d.CanSendVideos,
		CanSendVideoNotes:     d.CanSendVideoNotes,
		CanSendVoiceNotes:     d.CanSendVoiceNotes,
		CanSendPolls:          d.CanSendPolls,
		CanSendOtherMessages:  d.CanSendOtherMessages,
		CanAddWebPagePreviews: d.CanAddWebPagePreviews,
		CanChangeInfo:         d.CanChangeInfo,
		CanInviteUsers:        d.CanInviteUsers,
		CanPinMessages:        d.CanPinMessages,
		CanManageTopics:       d.CanManageTopics,
		CanEditTag:            d.CanEditTag,
		CanReactToMessages:    d.CanReactToMessages,
	}
}

func chatPermissionsSnapshotToDoc(p *ChatPermissionsSnapshot) *mongostore.ChatPermissionsSnapshotDoc {
	if p == nil {
		return nil
	}
	return &mongostore.ChatPermissionsSnapshotDoc{
		CanSendMessages:       p.CanSendMessages,
		CanSendAudios:         p.CanSendAudios,
		CanSendDocuments:      p.CanSendDocuments,
		CanSendPhotos:         p.CanSendPhotos,
		CanSendVideos:         p.CanSendVideos,
		CanSendVideoNotes:     p.CanSendVideoNotes,
		CanSendVoiceNotes:     p.CanSendVoiceNotes,
		CanSendPolls:          p.CanSendPolls,
		CanSendOtherMessages:  p.CanSendOtherMessages,
		CanAddWebPagePreviews: p.CanAddWebPagePreviews,
		CanChangeInfo:         p.CanChangeInfo,
		CanInviteUsers:        p.CanInviteUsers,
		CanPinMessages:        p.CanPinMessages,
		CanManageTopics:       p.CanManageTopics,
		CanEditTag:            p.CanEditTag,
		CanReactToMessages:    p.CanReactToMessages,
	}
}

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
		Permissions:                  chatPermissionsSnapshotFromDoc(d.Permissions),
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
		Permissions:                  chatPermissionsSnapshotToDoc(c.Permissions),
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

func vipsFromDoc(m map[string]mongostore.VIPEntry) map[string]VIPEntry {
	if m == nil {
		return nil
	}
	out := make(map[string]VIPEntry, len(m))
	for k, v := range m {
		out[k] = VIPEntry{AddedBy: v.AddedBy, Reason: v.Reason, CreatedAt: v.CreatedAt}
	}
	return out
}

func vipsToDoc(m map[string]VIPEntry) map[string]mongostore.VIPEntry {
	if m == nil {
		return nil
	}
	out := make(map[string]mongostore.VIPEntry, len(m))
	for k, v := range m {
		out[k] = mongostore.VIPEntry{AddedBy: v.AddedBy, Reason: v.Reason, CreatedAt: v.CreatedAt}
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

// SettingsGetter is the minimal surface dispatcher/message-analyzer's hot
// paths actually need from a settings source — satisfied by *Store, so each
// service's own field type can be declared against this interface instead
// of the concrete struct. This used to also be satisfied by an in-process
// *LocalCache decorator (plan 091 phase 3 item 2); that was removed
// 2026-09-07 after Store.Get itself turned out to already implement the
// exact "get-if-fresh-else-refresh" shape a caller-side cache would have
// added (see redisstore.GetRawGroupSettings/SetRawGroupSettings, called
// from Get/refreshCache below) — a second cache in front of a cache would
// only add a redundant network round trip, defeating the whole point.
// SettingsGetter is kept anyway: it costs nothing (*Store already satisfies
// it) and still lets a test inject a fake with no real Mongo/Redis behind
// it, exactly as this package's other tests already do.
type SettingsGetter interface {
	Get(ctx context.Context, groupID int64) (*Snapshot, error)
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
// Mongo and repopulates the cache. A Mongo failure returns a Degraded
// snapshot (system defaults, possibly-empty immunity lists) rather than
// an error, so display paths keep working — but a degraded snapshot is
// never a basis for punishment: punitive callers must decide through
// CheckImmunity, which reports it as unknown (fail-closed). A cached
// snapshot for a different group, or a degraded one, is never trusted.
func (s *Store) Get(ctx context.Context, groupID int64) (*Snapshot, error) {
	// Found 2026-08-16: this dereferenced s.redis unconditionally, panicking
	// whenever a caller deliberately constructs New(mongo, nil, ...) (two
	// existing integration tests — exemptions_test.go, panel_pv_test.go —
	// already do this to test against Mongo without also depending on
	// Redis being up) rather than falling back to Mongo directly, the same
	// graceful degradation this function's own doc comment already
	// promises for a Mongo failure.
	if s.redis != nil {
		if raw, found, err := s.redis.GetRawGroupSettings(ctx, groupID, s.ttl); err == nil && found {
			var snap Snapshot
			if json.Unmarshal(raw, &snap) == nil && snap.GroupID == groupID && !snap.Degraded {
				s.maybeBackfillVersion(groupID, &snap)
				return &snap, nil
			}
		}
	}
	snap, err := s.reload(ctx, groupID)
	if err == nil {
		s.maybeBackfillVersion(groupID, snap)
	}
	return snap, err
}

// backfilling tracks which groups currently have a version-backfill
// goroutine in flight, in this process — a lightweight dedupe so a burst
// of messages in the same group right after a deploy doesn't each spawn
// their own redundant UpdateSettings call. Doesn't coordinate across
// processes/services (each has its own Store instance, one per running
// binary): a handful of redundant writes across services is an
// acceptable, self-limiting cost (UpdateSettings' own optimistic-
// concurrency retry loop already makes concurrent writers safe, just not
// free) — not worth Redis-based cross-process coordination for a
// one-time-per-deploy event.
var backfilling sync.Map // map[int64]struct{}

// maybeBackfillVersion triggers Settings.AppVersion's own described
// self-heal, best-effort and non-blocking: the caller of Get always gets
// back exactly what was just read, stale AppVersion and all — the
// backfilled document takes effect starting with the group's NEXT read,
// exactly matching /setup's own "materialize the complete current
// Settings shape" precedent (handleSetupCommand's already-configured
// branch), just triggered automatically by traffic instead of an admin
// re-running a command.
func (s *Store) maybeBackfillVersion(groupID int64, snap *Snapshot) {
	if snap.Degraded || snap.Settings.AppVersion == CurrentAppVersion {
		return
	}
	if _, already := backfilling.LoadOrStore(groupID, struct{}{}); already {
		return
	}
	fromVersion := snap.Settings.AppVersion
	go func() {
		defer backfilling.Delete(groupID)
		if _, err := s.UpdateSettings(context.Background(), groupID, func(settings *Settings) {
			applyVersionMigrations(fromVersion, settings)
			settings.AppVersion = CurrentAppVersion
		}); err != nil {
			s.log.Warn("groupsettings: version backfill failed", logger.Int64("group_id", groupID), logger.Error(err))
			return
		}
		s.log.Info("groupsettings: version backfill complete", logger.Int64("group_id", groupID), logger.Int("app_version", CurrentAppVersion))
	}()
}

// reload always reads Mongo fresh (bypassing Redis), rebuilds the full
// snapshot, and refreshes the cache before returning.
func (s *Store) reload(ctx context.Context, groupID int64) (*Snapshot, error) {
	settingsDoc, found, err := s.mongo.GetGroupSettings(ctx, groupID)
	if err != nil {
		// Degraded, and deliberately not cached: defaults carry no
		// VIP/exemption lists, so caching this would freeze "nobody is
		// immune" into the sliding-TTL cache (fix-COURT.md E-FIX-01).
		s.log.Warn("groupsettings: mongo read failed — degraded snapshot, not cached", logger.Int64("group_id", groupID), logger.Error(err))
		return &Snapshot{GroupID: groupID, Settings: defaultSettings(), Degraded: true}, nil
	}

	settings := defaultSettings()
	version := int64(0)
	if found {
		settings = settingsFromDoc(*settingsDoc)
		version = settingsDoc.Version
	}

	adminDocs, err := s.mongo.GetGroupAdmins(ctx, groupID)
	degraded := false
	if err != nil {
		// Same rule as a settings failure: an unread admin list is
		// unknown immunity, not "no admins", and must not be cached.
		s.log.Warn("groupsettings: mongo admin read failed — degraded snapshot, not cached", logger.Int64("group_id", groupID), logger.Error(err))
		adminDocs = nil
		degraded = true
	}

	snap := &Snapshot{
		GroupID:   groupID,
		Version:   version,
		Settings:  settings,
		Admins:    adminsFromDocs(adminDocs),
		UpdatedAt: time.Now().UTC(),
		Degraded:  degraded,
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
	if s.redis == nil || snap.Degraded {
		return
	}
	b, err := json.Marshal(snap)
	if err != nil {
		return
	}
	if err := s.redis.SetRawGroupSettings(ctx, snap.GroupID, b, s.ttl); err != nil {
		s.log.Warn("groupsettings: redis cache refresh failed", logger.Int64("group_id", snap.GroupID), logger.Error(err))
	}
}

func settingsFromDoc(doc mongostore.GroupSettingsDoc) Settings {
	defaults := defaultSettings()
	autoDeleteSecs := doc.AutoDeleteSecs
	if autoDeleteSecs == nil {
		autoDeleteSecs = defaults.AutoDeleteSecs
	}
	botMessageDedupSecs := defaults.BotMessageDedupSecs
	if doc.BotMessageDedupSecs != nil {
		botMessageDedupSecs = *doc.BotMessageDedupSecs
	}
	commandCleanupSecs := defaults.CommandCleanupSecs
	if doc.CommandCleanupSecs != nil {
		commandCleanupSecs = *doc.CommandCleanupSecs
	}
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
		WarnLimitAction:              models.PolicyAction(doc.WarnLimitAction),
		WarnLimitDuration:            doc.WarnLimitDuration,
		BlockForwarded:               doc.BlockForwarded,
		MaxHashtagsAllowed:           doc.MaxHashtagsAllowed,
		BlockInlineBots:              doc.BlockInlineBots,
		AutoDeleteSecs:               autoDeleteSecs,
		BotMessageDedupSecs:          botMessageDedupSecs,
		CommandCleanupSecs:           commandCleanupSecs,
		BlockFiles:                   doc.BlockFiles,
		BlockTelegramService:         doc.BlockTelegramService,
		BlockUnknownBots:             doc.BlockUnknownBots,
		BlockBotAdder:                doc.BlockBotAdder,
		BlockPublicCommands:          doc.BlockPublicCommands,
		WelcomeEnabled:               doc.WelcomeEnabled,
		BlockTabchi:                  doc.BlockTabchi,
		ShareGlobalPatterns:          doc.ShareGlobalPatterns,
		TabchiHoneypot:               doc.TabchiHoneypot,
		AntiBetrayalEnabled:          doc.AntiBetrayalEnabled,
		AntiBetrayalWindowMinutes:    doc.AntiBetrayalWindowMinutes,
		AntiBetrayalMaxActions:       doc.AntiBetrayalMaxActions,
		Language:                     doc.Language,
		DryRunEnabled:                doc.DryRunEnabled,
		BanRevokeMessages:            doc.BanRevokeMessages,
		RulePolicy:                   rulePolicyFromDoc(doc.RulePolicy),
		Policies:                     doc.Policies,
		TopicOverrides:               doc.TopicOverrides,
		AppVersion:                   doc.AppVersion,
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
		BlockPin:                     doc.BlockPin,
		BlockJoinViaLink:             doc.BlockJoinViaLink,
		BlockMemberAdded:             doc.BlockMemberAdded,
		BlockVideoChat:               doc.BlockVideoChat,
		BlockCommunity:               doc.BlockCommunity,
		BlockSpoiler:                 doc.BlockSpoiler,
		BlockAnimatedSticker:         doc.BlockAnimatedSticker,
		BlockEditedMessage:           doc.BlockEditedMessage,
		BlockEditedMedia:             doc.BlockEditedMedia,
		BlockReply:                   doc.BlockReply,
		BlockExternalReply:           doc.BlockExternalReply,
		BlockGuestBot:                doc.BlockGuestBot,
		BlockAnonymousAdmin:          doc.BlockAnonymousAdmin,
		BlockPlainText:               doc.BlockPlainText,
		BlockNumbers:                 doc.BlockNumbers,
		BlockCode:                    doc.BlockCode,
		BlockBold:                    doc.BlockBold,
		BlockItalic:                  doc.BlockItalic,
		BlockHyperlink:               doc.BlockHyperlink,
		BlockPhone:                   doc.BlockPhone,
		BlockEmail:                   doc.BlockEmail,
		AllowedUsernames:             doc.AllowedUsernames,
		AllowedForwardSources:        doc.AllowedForwardSources,
		BlockForwardedChannel:        doc.BlockForwardedChannel,
		BlockForwardedUser:           doc.BlockForwardedUser,
		AllowedDomains:               doc.AllowedDomains,
		TempMediaSecs:                doc.TempMediaSecs,
		BlockCyrillic:                doc.BlockCyrillic,
		BlockEnglishText:             doc.BlockEnglishText,
		BlockPersianText:             doc.BlockPersianText,
		BlockZalgo:                   doc.BlockZalgo,
		BlockEmoji:                   doc.BlockEmoji,
		BlockMention:                 doc.BlockMention,
		BlockDuplicateMsg:            doc.BlockDuplicateMsg,
		BlockProfanity:               doc.BlockProfanity,
		MaxTextLength:                doc.MaxTextLength,
		MinTextLength:                doc.MinTextLength,
		ReportEnabled:                doc.ReportEnabled,
		ReportTagAdmins:              doc.ReportTagAdmins,
		ReportNotifyOwner:            doc.ReportNotifyOwner,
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
		GroupCleanupHours:            doc.GroupCleanupHours,
		GroupCleanupTimezone:         doc.GroupCleanupTimezone,
		GroupCleanupLastMessageID:    doc.GroupCleanupLastMessageID,
		PointsEnabled:                doc.PointsEnabled,
		PointsPerMessage:             doc.PointsPerMessage,
		PointsCooldownSecs:           doc.PointsCooldownSecs,
		PointsPerLevel:               doc.PointsPerLevel,
		Filters:                      filtersFromDoc(doc.Filters),
		MediaFilters:                 mediaFiltersFromDoc(doc.MediaFilters),
		Exemptions:                   exemptionsFromDoc(doc.Exemptions),
		Titles:                       titlesFromDoc(doc.Titles),
		VIPs:                         vipsFromDoc(doc.VIPs),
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
	botMessageDedupSecs := s.BotMessageDedupSecs
	commandCleanupSecs := s.CommandCleanupSecs
	return mongostore.GroupSettingsDoc{
		GroupID:                   groupID,
		AntiSpamEnabled:           s.AntiSpamEnabled,
		NSFWEnabled:               s.NSFWEnabled,
		CrossGroupEnabled:         s.CrossGroupEnabled,
		FloodMaxMsgs:              s.FloodMaxMsgs,
		FloodWindowSecs:           s.FloodWindowSecs,
		MaxLinksAllowed:           s.MaxLinksAllowed,
		WarnLimit:                 s.WarnLimit,
		WarnLimitAction:           string(s.WarnLimitAction),
		WarnLimitDuration:         s.WarnLimitDuration,
		BlockForwarded:            s.BlockForwarded,
		MaxHashtagsAllowed:        s.MaxHashtagsAllowed,
		BlockInlineBots:           s.BlockInlineBots,
		AutoDeleteSecs:            s.AutoDeleteSecs,
		BotMessageDedupSecs:       &botMessageDedupSecs,
		CommandCleanupSecs:        &commandCleanupSecs,
		BlockFiles:                s.BlockFiles,
		BlockTelegramService:      s.BlockTelegramService,
		BlockUnknownBots:          s.BlockUnknownBots,
		BlockBotAdder:             s.BlockBotAdder,
		BlockPublicCommands:       s.BlockPublicCommands,
		WelcomeEnabled:            s.WelcomeEnabled,
		BlockTabchi:               s.BlockTabchi,
		ShareGlobalPatterns:       s.ShareGlobalPatterns,
		TabchiHoneypot:            s.TabchiHoneypot,
		AntiBetrayalEnabled:       s.AntiBetrayalEnabled,
		AntiBetrayalWindowMinutes: s.AntiBetrayalWindowMinutes,
		AntiBetrayalMaxActions:    s.AntiBetrayalMaxActions,
		Language:                  s.Language,
		DryRunEnabled:             s.DryRunEnabled,
		BanRevokeMessages:         s.BanRevokeMessages,
		RulePolicy:                rulePolicyToDoc(s.RulePolicy),
		Policies:                  s.Policies,
		TopicOverrides:            s.TopicOverrides,
		AppVersion:                s.AppVersion,
		BlockPhoto:                s.BlockPhoto,
		BlockVideo:                s.BlockVideo,
		BlockGif:                  s.BlockGif,
		BlockSticker:              s.BlockSticker,
		BlockVoice:                s.BlockVoice,
		BlockAudio:                s.BlockAudio,
		BlockVideoNote:            s.BlockVideoNote,
		BlockPoll:                 s.BlockPoll,
		BlockContact:              s.BlockContact,
		BlockLocation:             s.BlockLocation,
		BlockDice:                 s.BlockDice,
		BlockVenue:                s.BlockVenue,
		BlockGame:                 s.BlockGame,
		BlockStory:                s.BlockStory,
		BlockGiveaway:             s.BlockGiveaway,
		BlockChecklist:            s.BlockChecklist,
		BlockPin:                  s.BlockPin,
		BlockJoinViaLink:          s.BlockJoinViaLink,
		BlockMemberAdded:          s.BlockMemberAdded,
		BlockVideoChat:            s.BlockVideoChat,
		BlockCommunity:            s.BlockCommunity,
		BlockSpoiler:              s.BlockSpoiler,
		// BlockProfanity was mapped doc->Settings but never Settings->doc,
		// so turning the profanity lock off was read back, converted, and
		// then silently dropped on write: it reverted to nil (= enabled) on
		// every save. From the panel it looked like the button did nothing,
		// and because the action row only opens when a lock is switched ON,
		// the lock could never be given an action either. Found 2026-08-22
		// from a live report; TestSettingsDocRoundTrip now covers the whole
		// struct so no field can be one-directional again.
		BlockProfanity:               s.BlockProfanity,
		BlockAnimatedSticker:         s.BlockAnimatedSticker,
		BlockEditedMessage:           s.BlockEditedMessage,
		BlockEditedMedia:             s.BlockEditedMedia,
		BlockReply:                   s.BlockReply,
		BlockExternalReply:           s.BlockExternalReply,
		BlockGuestBot:                s.BlockGuestBot,
		BlockAnonymousAdmin:          s.BlockAnonymousAdmin,
		BlockPlainText:               s.BlockPlainText,
		BlockNumbers:                 s.BlockNumbers,
		BlockCode:                    s.BlockCode,
		BlockBold:                    s.BlockBold,
		BlockItalic:                  s.BlockItalic,
		BlockHyperlink:               s.BlockHyperlink,
		BlockPhone:                   s.BlockPhone,
		BlockEmail:                   s.BlockEmail,
		AllowedUsernames:             s.AllowedUsernames,
		AllowedForwardSources:        s.AllowedForwardSources,
		BlockForwardedChannel:        s.BlockForwardedChannel,
		BlockForwardedUser:           s.BlockForwardedUser,
		AllowedDomains:               s.AllowedDomains,
		TempMediaSecs:                s.TempMediaSecs,
		BlockCyrillic:                s.BlockCyrillic,
		BlockEnglishText:             s.BlockEnglishText,
		BlockPersianText:             s.BlockPersianText,
		BlockZalgo:                   s.BlockZalgo,
		BlockEmoji:                   s.BlockEmoji,
		BlockMention:                 s.BlockMention,
		BlockDuplicateMsg:            s.BlockDuplicateMsg,
		MaxTextLength:                s.MaxTextLength,
		MinTextLength:                s.MinTextLength,
		ReportEnabled:                s.ReportEnabled,
		ReportTagAdmins:              s.ReportTagAdmins,
		ReportNotifyOwner:            s.ReportNotifyOwner,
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
		GroupCleanupHours:            s.GroupCleanupHours,
		GroupCleanupTimezone:         s.GroupCleanupTimezone,
		GroupCleanupLastMessageID:    s.GroupCleanupLastMessageID,
		PointsEnabled:                s.PointsEnabled,
		PointsPerMessage:             s.PointsPerMessage,
		PointsCooldownSecs:           s.PointsCooldownSecs,
		PointsPerLevel:               s.PointsPerLevel,
		Filters:                      filtersToDoc(s.Filters),
		MediaFilters:                 mediaFiltersToDoc(s.MediaFilters),
		Exemptions:                   exemptionsToDoc(s.Exemptions),
		Titles:                       titlesToDoc(s.Titles),
		VIPs:                         vipsToDoc(s.VIPs),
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
