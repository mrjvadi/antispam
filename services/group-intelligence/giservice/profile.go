package giservice

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/botregistry"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// LocalProfile is Plan 011 §18 Phase C item 4's local aggregate/profile —
// "without ever calling an external AI" is Phase C's whole point (see this
// service's own package doc comment) — assembled entirely by reading back
// what shared/redisstore's Group Intelligence primitives (plans 053/056/
// 060) already store for one group's CURRENT window bucket. This is a
// pure read path: LocalProfile itself is never written to Redis/Mongo, and
// nothing in this package feeds it to a consumer, per §18 Phase C item 6's
// explicit "no Mongo profile or auto presentation yet."
//
// LanguageDistribution is deliberately ABSENT from this type — BLOCKED,
// not guessed at: models.MessageObservedEvent (plan 040) carries no Text
// field at all, by that struct's own explicit design (its doc comment:
// "Text/Entities can be added... once Phase C exists to actually redact
// and consume them"), so shared/groupintel.ExtractFeatures (which takes a
// text string) cannot be called from this consumer today. Adding a Text
// field to MessageObservedEvent is a live-dispatcher-hot-path change
// touching PII-redaction policy (plan 011 Phase A, shared/redact/pii.go)
// that deserves its own dedicated pass — explicitly out of scope here, per
// this service's own child plan.
type LocalProfile struct {
	GroupID int64
	// WindowBucket is the current window this snapshot reflects — the
	// same fixed-size bucket windowBucket(time.Now(), ...) would compute
	// right now, so a caller polling LocalProfile repeatedly sees it
	// advance every WindowBucketSize.
	WindowBucket string

	// ── Volume (§18 Phase C item 4) ──────────────────────────────────────
	MessageCount     int64
	EditCount        int64
	ContributorCount int64

	// ── Media mix (§18 Phase C item 4) — message_kind -> count, this
	// window only. Never nil (always at least an empty map).
	MediaMix map[string]int64

	// ── Reply/command/forward ratio inputs (§18 Phase C item 4) — raw
	// counts, not pre-divided by MessageCount; a caller decides how (or
	// whether) to present a ratio, this type only carries the inputs.
	ReplyCount     int64
	CommandCount   int64
	ForwardedCount int64
	InlineBotCount int64

	// ── Activity buckets (§18 Phase C item 4) — hour-of-week (0-167) ->
	// message count, NOT scoped to WindowBucket (see
	// shared/redisstore/groupintelligence.go's gi:hourbucket doc comment
	// for why: a per-window hour histogram would almost always be a
	// single data point). Never nil.
	HourOfWeekCounts map[int]int64

	// ── Coverage (§4.3 / §18 Phase C item 4) — "how much do we actually
	// see," from shared/botregistry's own versioned fact store, never
	// guessed. CoverageKnown is false when no visibility facts have ever
	// been recorded for whichever bot currently owns this group's
	// ingress lease (or when this group has no ingress owner at all yet)
	// — Coverage is then its Go zero value, which callers must not
	// mistake for VisibilityModeUnknown (a real, derived value); check
	// CoverageKnown first.
	Coverage      botregistry.ObservationCoverage
	CoverageKnown bool
}

// LocalProfile assembles groupID's current-window local profile. Tolerant
// by design (§8.4, Group Intelligence noncritical): only the primary
// bucket-snapshot read is a hard failure (without it there is no profile
// at all); contributor count, hour-of-week histogram, and coverage each
// degrade to their zero value with a logged warning on their own
// independent failure, rather than failing the whole call.
func (s *Service) LocalProfile(ctx context.Context, groupID int64) (LocalProfile, error) {
	wb := windowBucket(time.Now(), s.cfg.WindowBucketSize)
	profile := LocalProfile{
		GroupID:          groupID,
		WindowBucket:     wb,
		MediaMix:         map[string]int64{},
		HourOfWeekCounts: map[int]int64{},
	}

	snap, err := s.redis.GIBucketSnapshot(ctx, groupID, wb)
	if err != nil {
		return LocalProfile{}, fmt.Errorf("local profile: bucket snapshot: %w", err)
	}
	applyBucketSnapshot(&profile, snap)

	if contrib, err := s.redis.GIContributorCount(ctx, groupID, wb); err != nil {
		s.log.Warn("local profile: contributor count failed", logger.Error(err), logger.Int64("group_id", groupID))
	} else {
		profile.ContributorCount = contrib
	}

	if hours, err := s.redis.GIHourBuckets(ctx, groupID); err != nil {
		s.log.Warn("local profile: hour buckets failed", logger.Error(err), logger.Int64("group_id", groupID))
	} else {
		profile.HourOfWeekCounts = hours
	}

	s.applyCoverage(ctx, groupID, &profile)

	return profile, nil
}

// applyBucketSnapshot decodes GIBucketSnapshot's raw string map into
// LocalProfile's typed fields — a pure function, directly unit-testable
// without live Redis (the actual field-naming contract observeEventScript
// writes and this function must agree on: message_count, edit_count,
// kind:<message_kind>, reply_count, command_count, forwarded_count,
// inline_bot_count).
func applyBucketSnapshot(profile *LocalProfile, snap map[string]string) {
	for field, raw := range snap {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			continue // defensive only — every field this script writes is HINCRBY'd, always an integer string
		}
		switch {
		case field == "message_count":
			profile.MessageCount = n
		case field == "edit_count":
			profile.EditCount = n
		case field == "reply_count":
			profile.ReplyCount = n
		case field == "command_count":
			profile.CommandCount = n
		case field == "forwarded_count":
			profile.ForwardedCount = n
		case field == "inline_bot_count":
			profile.InlineBotCount = n
		case strings.HasPrefix(field, "kind:"):
			profile.MediaMix[strings.TrimPrefix(field, "kind:")] = n
		}
	}
}

// applyCoverage resolves groupID's current ingress-owning bot (§18 Phase C
// item 4's practical answer to "which bot's visibility facts represent
// this group's coverage" — botregistry has no group-level, bot-agnostic
// coverage concept, only per-(bot,group) facts, and GetIngressBot is
// already this codebase's own "which bot currently owns this group"
// primitive, reused here rather than inventing a second one) and reads
// that bot's ObservationCoverage. Every failure degrades silently to
// CoverageKnown=false with a logged warning — coverage is itself only a
// signal, never something this noncritical service should error the whole
// profile call over.
func (s *Service) applyCoverage(ctx context.Context, groupID int64, profile *LocalProfile) {
	if s.bots == nil {
		return
	}
	botID, found, err := s.bots.GetIngressBot(ctx, groupID)
	if err != nil {
		s.log.Warn("local profile: ingress bot lookup failed", logger.Error(err), logger.Int64("group_id", groupID))
		return
	}
	if !found {
		return
	}
	cov, covFound, err := s.bots.GetVisibilityCoverage(ctx, botID, groupID, s.cfg.VisibilityStaleAfter)
	if err != nil {
		s.log.Warn("local profile: visibility coverage failed", logger.Error(err), logger.Int64("group_id", groupID))
		return
	}
	if !covFound {
		return
	}
	profile.Coverage = cov
	profile.CoverageKnown = true
}
