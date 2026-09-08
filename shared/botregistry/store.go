package botregistry

import (
	"context"
	"encoding/json"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// Store is the central Bot Registry coordinator (prog.md §7): Postgres holds
// the stable, historical bot-to-group membership/capability record; Redis
// caches the fast runtime paths (ingress lease, health, candidate list) that
// gateway and action-worker read on every message/action. Publishing bot
// registry events is best-effort — pub may be nil (e.g. in tests), and a
// publish failure never blocks a caller.
type Store struct {
	pg            *pgstore.Store
	redis         *redisstore.Store
	pub           *publisher.Publisher
	candidatesTTL time.Duration
	log           *logger.Logger
}

func New(pg *pgstore.Store, redis *redisstore.Store, pub *publisher.Publisher, candidatesTTL time.Duration, log *logger.Logger) *Store {
	return &Store{pg: pg, redis: redis, pub: pub, candidatesTTL: candidatesTTL, log: log}
}

// ── Ingress ownership (prog.md §5-6) ──────────────────────────────────────────

// AcquireOrRenewIngress claims or renews this bot's ingress lease for a
// group. Returns owned=false when another bot currently holds it — the
// caller (gateway) should drop the update in that case.
func (s *Store) AcquireOrRenewIngress(ctx context.Context, groupID, botID int64, leaseTTL time.Duration) (owned bool, err error) {
	owned, fresh, token, err := s.redis.AcquireOrRenewIngress(ctx, groupID, botID, leaseTTL)
	if err != nil {
		return false, err
	}
	if owned && fresh && s.pub != nil {
		if perr := s.pub.Publish(ctx, models.SubjectGroupIngressChanged, models.GroupIngressChangedEvent{
			GroupID: groupID, BotID: botID, FencingToken: token,
		}); perr != nil {
			s.log.Warn("botregistry: publish ingress-changed failed", logger.Int64("group_id", groupID), logger.Error(perr))
		}
	}
	return owned, nil
}

// GetIngressBot reads the current owner without acquiring — used for the
// fast per-update ownership check when a bot already believes it owns a
// group's lease from a recent acquire, to avoid a write on every message.
func (s *Store) GetIngressBot(ctx context.Context, groupID int64) (botID int64, found bool, err error) {
	return s.redis.GetIngressBot(ctx, groupID)
}

// ── Membership / capability (prog.md §7) ──────────────────────────────────────

// RecordGroupMembership persists a bot's Telegram admin rights in a group
// (called from the bot's own membership/promotion events) and immediately
// refreshes the Redis candidate cache — write-through, not invalidate.
func (s *Store) RecordGroupMembership(ctx context.Context, botID, groupID int64, canBan, canMute, canDelete, canRestrict bool) error {
	if err := s.pg.UpsertBotGroupPermission(ctx, pgstore.BotGroupPermission{
		BotID: botID, GroupID: groupID,
		CanBan: canBan, CanMute: canMute, CanDelete: canDelete, CanRestrict: canRestrict,
	}); err != nil {
		return err
	}
	s.refreshCandidates(ctx, groupID)
	if s.pub != nil {
		if perr := s.pub.Publish(ctx, models.SubjectBotGroupJoined, models.BotGroupEvent{
			BotID: botID, GroupID: groupID,
			CanBan: canBan, CanMute: canMute, CanDelete: canDelete, CanRestrict: canRestrict,
		}); perr != nil {
			// Same "log, don't drop silently" fix as AcquireOrRenewIngress's
			// own ingress-changed publish above (2026-08-10 audit) — every
			// reader still falls back to a live Redis/Postgres read on its
			// own (this event is an optimization, not a durability
			// requirement), so still non-fatal, just no longer invisible.
			s.log.Warn("botregistry: publish bot-group-joined failed", logger.Int64("group_id", groupID), logger.Int64("bot_id", botID), logger.Error(perr))
		}
	}
	return nil
}

// RemoveGroupMembership deletes a bot's membership record for a group
// (called when the bot is kicked/removed) and refreshes the candidate cache.
func (s *Store) RemoveGroupMembership(ctx context.Context, botID, groupID int64) error {
	if err := s.pg.RemoveBotGroupPermission(ctx, botID, groupID); err != nil {
		return err
	}
	s.refreshCandidates(ctx, groupID)
	if s.pub != nil {
		if perr := s.pub.Publish(ctx, models.SubjectBotGroupLeft, models.BotGroupEvent{BotID: botID, GroupID: groupID}); perr != nil {
			s.log.Warn("botregistry: publish bot-group-left failed", logger.Int64("group_id", groupID), logger.Int64("bot_id", botID), logger.Error(perr))
		}
	}
	return nil
}

// refreshCandidates rebuilds the group's Redis candidate cache from Postgres
// right after a membership change — best-effort, logged not propagated, so a
// cache-refresh failure never blocks the membership write that triggered it.
func (s *Store) refreshCandidates(ctx context.Context, groupID int64) {
	perms, err := s.pg.GetBotGroupPermissions(ctx, groupID)
	if err != nil {
		s.log.Warn("botregistry: refresh candidates read failed", logger.Int64("group_id", groupID), logger.Error(err))
		return
	}
	candidates := make([]Candidate, 0, len(perms))
	for _, p := range perms {
		candidates = append(candidates, Candidate{
			BotID: p.BotID, CanBan: p.CanBan, CanMute: p.CanMute, CanDelete: p.CanDelete, CanRestrict: p.CanRestrict,
		})
	}
	b, err := json.Marshal(candidates)
	if err != nil {
		return
	}
	if err := s.redis.SetRawCandidates(ctx, groupID, b, s.candidatesTTL); err != nil {
		s.log.Warn("botregistry: refresh candidates cache write failed", logger.Int64("group_id", groupID), logger.Error(err))
	}
}

// candidatesForGroup returns the group's bot membership list, Redis-cached
// with a sliding TTL and rebuilt from Postgres on a miss — mirrors the Group
// Snapshot cache-aside pattern in shared/groupsettings.
func (s *Store) candidatesForGroup(ctx context.Context, groupID int64) ([]Candidate, error) {
	if raw, found, err := s.redis.GetRawCandidates(ctx, groupID, s.candidatesTTL); err == nil && found {
		var candidates []Candidate
		if json.Unmarshal(raw, &candidates) == nil {
			return candidates, nil
		}
	}

	perms, err := s.pg.GetBotGroupPermissions(ctx, groupID)
	if err != nil {
		return nil, err
	}
	candidates := make([]Candidate, 0, len(perms))
	for _, p := range perms {
		candidates = append(candidates, Candidate{
			BotID: p.BotID, CanBan: p.CanBan, CanMute: p.CanMute, CanDelete: p.CanDelete, CanRestrict: p.CanRestrict,
		})
	}
	if b, err := json.Marshal(candidates); err == nil {
		_ = s.redis.SetRawCandidates(ctx, groupID, b, s.candidatesTTL)
	}
	return candidates, nil
}

// ── Health (prog.md §8) ────────────────────────────────────────────────────────

// ReportHealth records instanceID's own pending/latency/success/error/
// assigned-groups snapshot for h.BotID — see redisstore.ReportBotHealth's
// doc comment for why this is keyed per-instance (fleet-wide horizontal
// scaling means several instances can report for the same bot) and why it
// never touches h.FloodUntil (use ReportFlood for that instead).
func (s *Store) ReportHealth(ctx context.Context, instanceID string, h redisstore.BotHealth) error {
	return s.redis.ReportBotHealth(ctx, instanceID, h)
}

// ReportFlood records that botID is in a Telegram FloodWait until "until" —
// a fact about the bot's TOKEN, so it applies fleet-wide regardless of
// which instance observed the 429.
func (s *Store) ReportFlood(ctx context.Context, botID int64, until time.Time) error {
	return s.redis.ReportBotFlood(ctx, botID, until)
}

func (s *Store) Heartbeat(ctx context.Context, instanceID string, botID int64) error {
	return s.redis.Heartbeat(ctx, instanceID, botID)
}

// ── Action Bot selection (prog.md §9) ─────────────────────────────────────────

// WeightedScore combines pending queue depth, error rate, and API latency
// into a single "lower is better" figure — replacing botbalancer's crude
// pending*0.5 + floodScore*2.0 with the fuller factor list prog.md §8 asks
// for. A bot with no health record yet (never reported) scores as neutral
// rather than being excluded, so a freshly-registered bot is still usable.
func WeightedScore(h redisstore.BotHealth, hasHealth bool) float64 {
	if !hasHealth {
		return 0
	}
	errorRate := 0.0
	total := h.SuccessCount + h.ErrorCount
	if total > 0 {
		errorRate = float64(h.ErrorCount) / float64(total)
	}
	return float64(h.PendingQueue)*0.5 + errorRate*100 + h.LatencyMs*0.01
}

// IsHealthy excludes a bot whose heartbeat is stale (offline) or that is
// currently in an active FloodWait.
func IsHealthy(h redisstore.BotHealth, hasHealth bool, now time.Time, staleAfter time.Duration) bool {
	if !hasHealth {
		return true // never reported yet — assume healthy rather than starving a new bot
	}
	if !h.LastHeartbeat.IsZero() && now.Sub(h.LastHeartbeat) > staleAfter {
		return false
	}
	if !h.FloodUntil.IsZero() && now.Before(h.FloodUntil) {
		return false
	}
	return true
}

// CandidateActionBots returns eligible Action Bots for a group and required
// capability, best-first (lowest score first). A bot must be a recorded
// member of the group, hold the required Telegram capability, be healthy,
// and not be in an applicable FloodWait — per prog.md §9.
func (s *Store) CandidateActionBots(ctx context.Context, groupID int64, required Capability) ([]int64, error) {
	candidates, err := s.candidatesForGroup(ctx, groupID)
	if err != nil {
		return nil, err
	}

	const staleAfter = 60 * time.Second
	now := time.Now()

	type scored struct {
		botID int64
		score float64
	}
	var eligible []scored
	for _, c := range candidates {
		if !c.Has(required) {
			continue
		}
		health, hasHealth, err := s.redis.GetBotHealth(ctx, c.BotID)
		if err != nil {
			s.log.Warn("botregistry: health read failed — treating as unknown", logger.Int64("bot_id", c.BotID), logger.Error(err))
			hasHealth = false
		}
		if !IsHealthy(health, hasHealth, now, staleAfter) {
			continue
		}
		eligible = append(eligible, scored{botID: c.BotID, score: WeightedScore(health, hasHealth)})
	}

	// stable best-first sort (simple insertion sort — candidate lists are
	// small, at most a handful of bots per group)
	for i := 1; i < len(eligible); i++ {
		for j := i; j > 0 && eligible[j].score < eligible[j-1].score; j-- {
			eligible[j], eligible[j-1] = eligible[j-1], eligible[j]
		}
	}

	out := make([]int64, len(eligible))
	for i, e := range eligible {
		out[i] = e.botID
	}
	return out, nil
}

// ── Visibility facts (Plan 011 §4.3, plan 051) ─────────────────────────────
// Runtime-only, like Health above — never persisted to Postgres, since this
// is a live "what can we currently observe" fact, not a historical record.
// A versioned per-(bot,group) Redis hash storing exactly the two facts §4.3
// says visibility_mode must be built from, so a future Group Intelligence
// consumer never has to guess it either. No caller in this codebase invokes
// these methods yet (see plan 051's own scope boundary — bot-level capture
// is wired up in action-worker's telegramclient.go, per-group admin capture
// is not wired into dispatcher/events-manager's live chat_member handling
// in this sub-step); this is foundation storage only, matching plan 049's
// own "zero call sites, pure/foundation work only" precedent.

// VisibilityFacts are the raw, source-of-truth signals RecordVisibilityFacts
// combines into a versioned ObservationCoverage record — never itself
// stored as-is, only used to refresh one.
type VisibilityFacts struct {
	// CanReadAllGroupMessages is getMe's own field of the same name — true
	// when this bot's Group Privacy mode is disabled in BotFather.
	CanReadAllGroupMessages bool
	// BotIsAdmin is this bot's latest known admin status in this specific
	// group, from a my_chat_member snapshot.
	BotIsAdmin bool
}

// RecordVisibilityFacts stores this bot's latest visibility facts for a
// group. StartedAt is preserved across calls (the first-ever-observed
// timestamp for this bot/group pair); LastObservedAt always advances to
// now — this is what "versioned" means here: every call is a new version of
// the same running fact, not a fresh record. Best-effort like ReportHealth:
// a write failure here should never block whatever future caller records
// membership or health data alongside it.
func (s *Store) RecordVisibilityFacts(ctx context.Context, botID, groupID int64, facts VisibilityFacts) error {
	return s.redis.SetBotVisibilityFacts(ctx, botID, groupID, redisstore.VisibilityFactsInput{
		CanReadAllGroupMessages: facts.CanReadAllGroupMessages,
		BotIsAdmin:              facts.BotIsAdmin,
		ObservedAt:              time.Now(),
	})
}

// GetVisibilityCoverage returns this bot's latest recorded
// ObservationCoverage for a group, with VisibilityMode freshly derived
// against staleAfter at read time — never trusting a mode baked in at write
// time, since "fresh" is inherently relative to now, not to when the fact
// was captured. found=false when nothing has ever been recorded for this
// (bot, group) pair (distinct from VisibilityModeUnknown, which means a
// record exists but has gone stale).
func (s *Store) GetVisibilityCoverage(ctx context.Context, botID, groupID int64, staleAfter time.Duration) (ObservationCoverage, bool, error) {
	raw, found, err := s.redis.GetBotVisibilityFacts(ctx, botID, groupID)
	if err != nil || !found {
		return ObservationCoverage{}, false, err
	}
	fresh := !raw.LastObservedAt.IsZero() && time.Since(raw.LastObservedAt) <= staleAfter
	return ObservationCoverage{
		StartedAt:          raw.StartedAt,
		LastObservedAt:     raw.LastObservedAt,
		VisibilityMode:     DeriveVisibilityMode(raw.BotIsAdmin, raw.CanReadAllGroupMessages, fresh),
		HistoricalCoverage: HistoricalCoverageSinceFeatureEnabledOnly,
		DeletionCoverage:   DeletionCoverageUnavailable,
		BotIsAdmin:         raw.BotIsAdmin,
		PrivacyDisabled:    raw.CanReadAllGroupMessages,
	}, true, nil
}
