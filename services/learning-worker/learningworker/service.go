// Package learningworker is the Moderation Intelligence Engine's active
// half (prog.md §32) — the "learning-worker" that db/migrations/019's own
// comment referred to before it existed.
//
// It is a periodic sweep, not a message consumer, and that is a deliberate
// architectural choice: learning here is aggregate analysis over a time
// window ("in the last 14 days, admins reversed 12 of 14 mute actions this
// rule drove"), not a reaction to any single event. Reacting per-message
// would also violate §32.5's central rule — "One admin action must not
// create a permanent rule."
//
// It draws conclusions and never applies them. Every output is a proposal
// in learning_recommendations, surfaced to admins in /panel → پیشنهادها,
// waiting on the explicit approval §32.5 mandates. The worker holds no
// authority to change a group's settings.
package learningworker

import (
	"context"
	"fmt"
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

type Service struct {
	pg       *pgstore.Store
	settings *groupsettings.Store
	log      *logger.Logger
	cfg      Config
}

func New(pg *pgstore.Store, settings *groupsettings.Store, log *logger.Logger) *Service {
	return &Service{pg: pg, settings: settings, log: log, cfg: LoadConfig()}
}

func (s *Service) Name() string { return "learning-worker" }

// Start runs one sweep immediately (so a fresh deploy produces something
// without waiting a full interval) and then on every tick until ctx ends.
func (s *Service) Start(ctx context.Context) error {
	s.log.Info("learning-worker started",
		logger.String("interval", s.cfg.Interval.String()),
		logger.Int("window_days", s.cfg.WindowDays))

	s.sweep(ctx)

	ticker := time.NewTicker(s.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			s.sweep(ctx)
		}
	}
}

// sweep analyses every known group once. Errors are logged per group and
// never abort the pass — one group with unusual data must not stop the
// rest of the fleet from learning.
func (s *Service) sweep(ctx context.Context) {
	start := time.Now()
	groupIDs, err := s.pg.GetAllGroupIDs(ctx)
	if err != nil {
		s.log.Warn("learning-worker: group list failed", logger.Error(err))
		return
	}

	since := time.Now().AddDate(0, 0, -s.cfg.WindowDays)
	var produced int
	// consenting collects the groups that opted into §32.8's shared
	// library, built here during the pass we already fetch settings in
	// rather than re-reading every group's settings a second time.
	var consenting []int64
	for _, groupID := range groupIDs {
		n, err := s.analyzeGroup(ctx, groupID, since)
		if err != nil {
			s.log.Warn("learning-worker: group analysis failed",
				logger.Error(err), logger.Int64("group_id", groupID))
			continue
		}
		produced += n
		if snap, err := s.settings.Get(ctx, groupID); err == nil && snap.Settings.ShareGlobalPatterns {
			consenting = append(consenting, groupID)
		}
	}

	// Universal patterns are mined once per sweep, across only the groups
	// that consented — never the whole fleet.
	s.mineUniversalPatterns(ctx, since, consenting)

	sweepDuration.Observe(time.Since(start).Seconds())
	groupsAnalyzed.Set(float64(len(groupIDs)))
	s.log.Info("learning-worker sweep complete",
		logger.Int("groups", len(groupIDs)),
		logger.Int("recommendations", produced),
		logger.String("took", time.Since(start).String()))
}

// analyzeGroup runs all three miners for one group and returns how many
// proposals were written or refreshed.
func (s *Service) analyzeGroup(ctx context.Context, groupID int64, since time.Time) (int, error) {
	var produced int

	n, err := s.mineFalsePositives(ctx, groupID, since)
	if err != nil {
		return produced, fmt.Errorf("false positives: %w", err)
	}
	produced += n

	n, err = s.mineCoverageGap(ctx, groupID, since)
	if err != nil {
		return produced, fmt.Errorf("coverage gap: %w", err)
	}
	produced += n

	n, err = s.mineAdDomains(ctx, groupID, since)
	if err != nil {
		return produced, fmt.Errorf("ad domains: %w", err)
	}
	produced += n

	n, err = s.mineAdminActionedDomains(ctx, groupID, since)
	if err != nil {
		return produced, fmt.Errorf("admin-actioned domains: %w", err)
	}
	produced += n

	return produced, nil
}

// mineAdminActionedDomains is the miner that can discover something NEW,
// and the direct answer to "اگه تصمیم ادمین برای مثلا ۱۰ پیام قبلی تا
// الان هست اون رو چه جوری پردازش میکنی؟".
//
// mineAdDomains above reads audit_log rows where rule_name='link_spam' —
// domains the bot ALREADY blocks — so it can only ever re-confirm
// existing knowledge. This one reads moderation_evidence: the derived
// features of the messages a human was reacting to when they moderated by
// hand. A domain that keeps showing up in the last ten messages of people
// admins keep removing is a domain the bot should have been catching, and
// that is §32.4's "Learn advertisement pattern / Suggest blacklist"
// exactly.
//
// botMissedOnly is true: an admin escalating something the bot already
// flagged says nothing new about the pattern.
func (s *Service) mineAdminActionedDomains(ctx context.Context, groupID int64, since time.Time) (int, error) {
	domains, err := s.pg.GetAdminActionedDomains(ctx, groupID, since, s.cfg.MinDomainHits, true)
	if err != nil {
		return 0, err
	}
	var n int
	for _, d := range domains {
		// Distinct offenders matter more than raw repetition: one chatty
		// spammer posting the same link ten times is weaker evidence than
		// three unrelated accounts posting it once each.
		if d.UserCount < s.cfg.MinDistinctUsers {
			continue
		}
		if err := s.pg.UpsertLearningRecommendation(ctx, pgstore.LearningRecommendation{
			GroupID:    groupID,
			Kind:       pgstore.LearnAdDomain,
			Subject:    d.Domain,
			SampleSize: d.Hits,
			Hits:       d.Hits,
			Confidence: domainConfidence(d.Hits, s.cfg.MinDomainHits),
			Detail:     fmt.Sprintf("%d hits / %d users (admin-removed)", d.Hits, d.UserCount),
			WindowDays: s.cfg.WindowDays,
		}); err != nil {
			return n, err
		}
		recommendationsProduced.WithLabelValues(pgstore.LearnAdDomain).Inc()
		n++
	}
	return n, nil
}

// mineUniversalPatterns answers "برای یادگیری‌های که برای همه‌ی گروه‌ها
// یکسان هست چیکار میکنی مثلا تبلیغات" — prog.md §32.8's Global Pattern
// Library, built from the strongest evidence that a pattern is universal
// rather than local: INDEPENDENT agreement. Admins of many unrelated
// groups, who never coordinated, each deciding by hand that the same
// domain was worth removing.
//
// Runs once per sweep across the whole fleet, not per group. §32.2's
// "learning must primarily be isolated per group" is respected by the
// MinUniversalGroups floor: a domain acted on in one or two groups stays
// those groups' business and never reaches the shared library.
//
// Nothing identifying crosses the boundary — the query returns only the
// domain string and counts, never a group id, user, or message.
func (s *Service) mineUniversalPatterns(ctx context.Context, since time.Time, consentingGroupIDs []int64) {
	if len(consentingGroupIDs) < s.cfg.MinUniversalGroups {
		// Fewer consenting groups than the breadth floor: nothing could
		// possibly qualify, and running the query would only scan for a
		// result that cannot exist.
		return
	}
	domains, err := s.pg.GetUniversalAdminActionedDomains(ctx, since, consentingGroupIDs, s.cfg.MinUniversalGroups, s.cfg.MinDomainHits)
	if err != nil {
		s.log.Warn("learning-worker: universal pattern mining failed", logger.Error(err))
		return
	}
	for _, d := range domains {
		// group_count is set absolutely here rather than incremented,
		// because this query recomputes the true distinct-group tally
		// over the window every sweep — passing it as a delta would
		// compound it on every run.
		if err := s.pg.SetGlobalPattern(ctx, pgstore.LearnAdDomain, d.Domain, d.GroupCount, d.Hits); err != nil {
			s.log.Warn("learning-worker: global pattern write failed",
				logger.Error(err), logger.String("pattern", d.Domain))
			continue
		}
		universalPatterns.Inc()
	}
	s.log.Info("learning-worker: universal patterns updated", logger.Int("patterns", len(domains)))
}

// mineFalsePositives implements §32.3. A rule whose actions admins keep
// undoing is producing false positives; the proposal is to loosen it.
//
// The confidence reported to the admin is the reversal rate itself — it
// is exactly "how often, historically, this rule was wrong here", which
// is the honest quantity to show, not a derived score.
func (s *Service) mineFalsePositives(ctx context.Context, groupID int64, since time.Time) (int, error) {
	stats, err := s.pg.GetRuleReversalStats(ctx, groupID, since, s.cfg.ReversalWindow, s.cfg.MinSamples)
	if err != nil {
		return 0, err
	}
	var n int
	for _, st := range stats {
		if st.ReversalRate < s.cfg.MinConfidence {
			continue
		}
		if err := s.pg.UpsertLearningRecommendation(ctx, pgstore.LearningRecommendation{
			GroupID:    groupID,
			Kind:       pgstore.LearnRuleFalsePositive,
			Subject:    st.RuleName,
			SampleSize: st.Actions,
			Hits:       st.Reversals,
			Confidence: st.ReversalRate,
			Detail:     fmt.Sprintf("%d/%d reversed", st.Reversals, st.Actions),
			WindowDays: s.cfg.WindowDays,
		}); err != nil {
			return n, err
		}
		recommendationsProduced.WithLabelValues(pgstore.LearnRuleFalsePositive).Inc()
		n++
	}
	return n, nil
}

// mineCoverageGap implements §32.4. When most moderation in a group is
// being done by hand, the bot is missing things the admins care about.
//
// Requires a real workload before saying anything (MinSamples): a group
// with three total actions, all manual, is not evidence of a coverage
// gap — it is a quiet group.
func (s *Service) mineCoverageGap(ctx context.Context, groupID int64, since time.Time) (int, error) {
	gap, err := s.pg.GetCoverageGap(ctx, groupID, since)
	if err != nil {
		return 0, err
	}
	total := gap.ManualActions + gap.AutomatedActions
	if total < s.cfg.MinSamples || gap.ManualRate < s.cfg.MinConfidence {
		return 0, nil
	}
	if err := s.pg.UpsertLearningRecommendation(ctx, pgstore.LearningRecommendation{
		GroupID:    groupID,
		Kind:       pgstore.LearnCoverageGap,
		Subject:    "", // whole-group observation: a missing rule has no name
		SampleSize: total,
		Hits:       gap.ManualActions,
		Confidence: gap.ManualRate,
		Detail:     fmt.Sprintf("%d/%d manual", gap.ManualActions, total),
		WindowDays: s.cfg.WindowDays,
	}); err != nil {
		return 0, err
	}
	recommendationsProduced.WithLabelValues(pgstore.LearnCoverageGap).Inc()
	return 1, nil
}

// mineAdDomains implements §32.5's worked example, and feeds §32.8's
// Global Pattern Library.
//
// The global contribution is gated on the group's own
// ShareGlobalPatterns setting because §32.8 requires it to be opt-in, and
// carries nothing but the bare domain string and a count — no group id,
// no user, no message. HasContributedGlobalPattern keeps group_count an
// honest distinct-group tally across repeated sweeps rather than
// inflating it every interval.
func (s *Service) mineAdDomains(ctx context.Context, groupID int64, since time.Time) (int, error) {
	domains, err := s.pg.GetEnforcedDomains(ctx, groupID, since, s.cfg.MinDomainHits)
	if err != nil {
		return 0, err
	}
	if len(domains) == 0 {
		return 0, nil
	}

	var n int
	for _, d := range domains {
		if err := s.pg.UpsertLearningRecommendation(ctx, pgstore.LearningRecommendation{
			GroupID:    groupID,
			Kind:       pgstore.LearnAdDomain,
			Subject:    d.Domain,
			SampleSize: d.Hits,
			Hits:       d.Hits,
			// A domain the bot blocked N times with nobody reversing it is
			// as close to a confirmed advertising source as this data gets;
			// confidence rises with the count and saturates, rather than
			// claiming certainty from a handful of hits.
			Confidence: domainConfidence(d.Hits, s.cfg.MinDomainHits),
			Detail:     fmt.Sprintf("%d hits", d.Hits),
			WindowDays: s.cfg.WindowDays,
		}); err != nil {
			return n, err
		}
		recommendationsProduced.WithLabelValues(pgstore.LearnAdDomain).Inc()
		n++
	}
	return n, nil
}

// domainConfidence maps a hit count onto 0..1, reaching 0.5 at the
// minimum threshold and approaching 1 asymptotically — so a domain seen
// exactly minHits times is reported as a coin-flip rather than a
// certainty, which is what that little evidence actually supports.
func domainConfidence(hits, minHits int) float64 {
	if minHits <= 0 {
		minHits = 1
	}
	ratio := float64(hits) / float64(minHits)
	return ratio / (ratio + 1)
}

// Config is the worker's tuning surface. Every threshold here maps to one
// of §32.5's required gates.
type Config struct {
	// Interval is how often a sweep runs.
	Interval time.Duration
	// WindowDays is §32.5's "time window" — how far back evidence counts.
	WindowDays int
	// MinSamples is §32.5's "minimum sample size".
	MinSamples int
	// MinConfidence is §32.5's "confidence threshold".
	MinConfidence float64
	// ReversalWindow bounds how long after an automated action a human
	// reversal still counts as undoing THAT action, rather than being an
	// unrelated later decision about the same user.
	ReversalWindow time.Duration
	// MinDomainHits is the sample floor for the domain miner specifically.
	MinDomainHits int
	// MinDistinctUsers stops one prolific spammer from looking like a
	// pattern: a domain must have been posted by at least this many
	// different accounts before it is proposed.
	MinDistinctUsers int
	// MinUniversalGroups is §32.8's breadth floor — how many INDEPENDENT
	// groups must have acted on a pattern before it is treated as
	// universal rather than local to them.
	MinUniversalGroups int
}

func LoadConfig() Config {
	return Config{
		Interval:           sharedcfg.Duration("LEARNING_SWEEP_INTERVAL", time.Hour),
		WindowDays:         sharedcfg.Int("LEARNING_WINDOW_DAYS", 14),
		MinSamples:         sharedcfg.Int("LEARNING_MIN_SAMPLES", 10),
		MinConfidence:      sharedcfg.Float("LEARNING_MIN_CONFIDENCE", 0.7),
		ReversalWindow:     sharedcfg.Duration("LEARNING_REVERSAL_WINDOW", 24*time.Hour),
		MinDomainHits:      sharedcfg.Int("LEARNING_MIN_DOMAIN_HITS", 5),
		MinDistinctUsers:   sharedcfg.Int("LEARNING_MIN_DISTINCT_USERS", 2),
		MinUniversalGroups: sharedcfg.Int("LEARNING_MIN_UNIVERSAL_GROUPS", 3),
	}
}
