// learning.go is the data half of the Moderation Intelligence Engine
// (prog.md §32) — the queries services/learning-worker runs on a timer,
// and the store for the conclusions it draws. See
// db/migrations/025_learning.sql for why no new INPUT table was needed.
package pgstore

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"
)

// Recommendation kinds.
const (
	// LearnRuleFalsePositive: an automated rule keeps being reversed by
	// admins (§32.3 — "Bot acts, admin reverses or rejects the action").
	LearnRuleFalsePositive = "rule_false_positive"
	// LearnCoverageGap: admins keep moderating by hand, meaning the bot
	// is missing things (§32.4 — "Bot does nothing, admin manually
	// moderates").
	LearnCoverageGap = "coverage_gap"
	// LearnAdDomain: one domain dominates this group's link enforcement
	// (§32.5's own worked example).
	LearnAdDomain = "ad_domain"
)

// Recommendation statuses.
const (
	LearnPending   = "pending"
	LearnApplied   = "applied"
	LearnDismissed = "dismissed"
)

// reversalActions / punitiveActions classify audit_log.action. Kept as
// SQL-side literals in the queries below rather than Go slices because
// they are part of the query's meaning, not a caller's choice.

// RuleReversalStat is one rule's reversal rate in a group — how often an
// action that rule drove was undone by a human.
type RuleReversalStat struct {
	RuleName     string
	Actions      int
	Reversals    int
	ReversalRate float64
}

// GetRuleReversalStats implements §32.3's false-positive signal. It pairs
// each automated punitive action (audit_log rows carrying a rule_name)
// against any reversal of the same target in the same group that follows
// it within reversalWindow, then reports per-rule rates.
//
// A reversal is the single most trustworthy negative signal available: a
// human looked at what the bot did and actively undid it. Unlike a
// review-queue dismissal it needs no special UI to be produced — it falls
// out of admins using /unban, /unmute and /unwarn normally.
func (s *Store) GetRuleReversalStats(ctx context.Context, groupID int64, since time.Time, reversalWindow time.Duration, minSamples int) ([]RuleReversalStat, error) {
	rows, err := s.db.QueryContext(ctx, `
		WITH acted AS (
			SELECT id, rule_name, target_id, created_at
			FROM audit_log
			WHERE group_id = $1 AND created_at >= $2
			  AND rule_name IS NOT NULL AND rule_name <> ''
			  AND action IN ('ban', 'mute', 'warn', 'global_ban', 'kick')
			  AND target_id IS NOT NULL
		),
		reversed AS (
			SELECT a.id, a.rule_name,
			       EXISTS (
			           SELECT 1 FROM audit_log r
			           WHERE r.group_id = $1
			             AND r.target_id = a.target_id
			             AND r.action IN ('unban', 'unmute', 'unwarn')
			             AND r.created_at > a.created_at
			             AND r.created_at <= a.created_at + $3::interval
			       ) AS was_reversed
			FROM acted a
		)
		SELECT rule_name, COUNT(*) AS actions,
		       COUNT(*) FILTER (WHERE was_reversed) AS reversals
		FROM reversed
		GROUP BY rule_name
		HAVING COUNT(*) >= $4
		ORDER BY reversals DESC
	`, groupID, since, intervalArg(reversalWindow), minSamples)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []RuleReversalStat
	for rows.Next() {
		var st RuleReversalStat
		if err := rows.Scan(&st.RuleName, &st.Actions, &st.Reversals); err != nil {
			return nil, err
		}
		if st.Actions > 0 {
			st.ReversalRate = float64(st.Reversals) / float64(st.Actions)
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// CoverageGap is §32.4's false-negative signal for one group: how much of
// the moderation in this group was done by a human rather than the bot.
type CoverageGap struct {
	ManualActions    int
	AutomatedActions int
	ManualRate       float64
}

// GetCoverageGap counts punitive actions in a window, split by whether a
// Rule drove them. A high manual share means admins are repeatedly
// cleaning up things the bot never flagged — §32.4's "Detect missing
// Rule" / "Recommend sensitivity adjustment".
//
// Deliberately a whole-group ratio rather than a per-rule one: a missing
// rule has, by definition, no rule name to attribute the gap to.
//
// 'purge' is deliberately absent from the action list below and must not
// be added: one purge deletes a whole range of messages, so counting it
// as a single "manual action" understates nothing but counting its
// message volume would wildly overstate the gap, and either way an admin
// clearing a range is not evidence that the bot missed a specific thing.
// 'del' does belong — it is one message an admin judged individually.
func (s *Store) GetCoverageGap(ctx context.Context, groupID int64, since time.Time) (CoverageGap, error) {
	var g CoverageGap
	err := s.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE rule_name IS NULL OR rule_name = ''),
			COUNT(*) FILTER (WHERE rule_name IS NOT NULL AND rule_name <> '')
		FROM audit_log
		WHERE group_id = $1 AND created_at >= $2
		  AND action IN ('ban', 'mute', 'warn', 'kick', 'del')
	`, groupID, since).Scan(&g.ManualActions, &g.AutomatedActions)
	if err != nil {
		return CoverageGap{}, err
	}
	if total := g.ManualActions + g.AutomatedActions; total > 0 {
		g.ManualRate = float64(g.ManualActions) / float64(total)
	}
	return g, nil
}

// DomainStat is one domain's enforcement count in a group.
type DomainStat struct {
	Domain string
	Hits   int
}

// GetEnforcedDomains mines §32.5's worked example ("admins deleted 46 of
// 49 messages containing links to example.com"). LinkRule records the
// offending domains as its Violation.Detail, which
// BuildActionsFromViolations folds into the action's Reason as
// "link_spam: a.com,b.com" and action-worker writes verbatim into
// audit_log.reason — so the domains are already durably recorded and only
// need splitting back out.
//
// The extraction is done in SQL rather than in Go so the whole window is
// aggregated database-side instead of streaming every audit row to the
// worker.
func (s *Store) GetEnforcedDomains(ctx context.Context, groupID int64, since time.Time, minHits int) ([]DomainStat, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT domain, COUNT(*) AS hits
		FROM (
			SELECT trim(unnest(string_to_array(split_part(reason, ': ', 2), ','))) AS domain
			FROM audit_log
			WHERE group_id = $1 AND created_at >= $2
			  AND rule_name = 'link_spam'
			  AND reason LIKE 'link_spam: %'
		) d
		WHERE domain <> ''
		GROUP BY domain
		HAVING COUNT(*) >= $3
		ORDER BY hits DESC
		LIMIT 20
	`, groupID, since, minHits)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []DomainStat
	for rows.Next() {
		var d DomainStat
		if err := rows.Scan(&d.Domain, &d.Hits); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ── Recommendation store ────────────────────────────────────────────────────

// LearningRecommendation is one row of learning_recommendations.
type LearningRecommendation struct {
	ID         int64
	GroupID    int64
	Kind       string
	Subject    string
	SampleSize int
	Hits       int
	Confidence float64
	Detail     string
	Status     string
	WindowDays int
	CreatedAt  time.Time
}

// UpsertLearningRecommendation writes or refreshes one proposal. The
// UNIQUE (group_id, kind, subject) constraint is §32.5's "pattern
// deduplication": re-running the miner refreshes the evidence on an
// existing proposal instead of stacking duplicates.
//
// status is deliberately NOT overwritten on conflict — an admin who
// dismissed a proposal has made a decision, and a later sweep finding the
// same pattern again must not quietly resurrect it as pending.
func (s *Store) UpsertLearningRecommendation(ctx context.Context, r LearningRecommendation) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO learning_recommendations
			(group_id, kind, subject, sample_size, hits, confidence, detail, window_days, status, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'pending', now())
		ON CONFLICT (group_id, kind, subject) DO UPDATE SET
			sample_size = EXCLUDED.sample_size,
			hits        = EXCLUDED.hits,
			confidence  = EXCLUDED.confidence,
			detail      = EXCLUDED.detail,
			window_days = EXCLUDED.window_days,
			updated_at  = now()
	`, r.GroupID, r.Kind, r.Subject, r.SampleSize, r.Hits, r.Confidence, r.Detail, r.WindowDays)
	return err
}

// CountPendingLearningRecommendations counts exactly what
// ListLearningRecommendations would return (minus its display limit) —
// added 2026-09-03 after a live panel walkthrough found the AI screen's
// «پیشنهادهای هوشمند» badge reading "(0)" while the screen behind it
// listed three real, actionable proposals. The badge only counted
// CountRuleRecommendations (rule false-positive stats); learning-worker's
// own findings, the other half of what that screen renders, were never
// counted at all. Callers must add both.
func (s *Store) CountPendingLearningRecommendations(ctx context.Context, groupID int64) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `
		SELECT count(*) FROM learning_recommendations
		WHERE group_id = $1 AND status = 'pending'
	`, groupID).Scan(&n)
	return n, err
}

// ListLearningRecommendations returns a group's pending proposals,
// strongest first.
func (s *Store) ListLearningRecommendations(ctx context.Context, groupID int64, limit int) ([]LearningRecommendation, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, group_id, kind, subject, sample_size, hits, confidence, detail, status, window_days, created_at
		FROM learning_recommendations
		WHERE group_id = $1 AND status = 'pending'
		ORDER BY confidence DESC, hits DESC
		LIMIT $2
	`, groupID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []LearningRecommendation
	for rows.Next() {
		var r LearningRecommendation
		if err := rows.Scan(&r.ID, &r.GroupID, &r.Kind, &r.Subject, &r.SampleSize, &r.Hits,
			&r.Confidence, &r.Detail, &r.Status, &r.WindowDays, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ResolveLearningRecommendation records an admin's decision — §32.5's
// mandatory approval gate. Returns the row as it was, so the caller knows
// what it is applying.
func (s *Store) ResolveLearningRecommendation(ctx context.Context, id, resolvedBy int64, status string) (LearningRecommendation, error) {
	var r LearningRecommendation
	err := s.db.QueryRowContext(ctx, `
		UPDATE learning_recommendations
		SET status = $3, resolved_by = $2, updated_at = now()
		WHERE id = $1 AND status = 'pending'
		RETURNING id, group_id, kind, subject, sample_size, hits, confidence, detail, status, window_days, created_at
	`, id, resolvedBy, status).Scan(&r.ID, &r.GroupID, &r.Kind, &r.Subject, &r.SampleSize, &r.Hits,
		&r.Confidence, &r.Detail, &r.Status, &r.WindowDays, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return LearningRecommendation{}, sql.ErrNoRows
	}
	return r, err
}

// ── Global pattern library (§32.8) ──────────────────────────────────────────

// SetGlobalPattern writes a pattern's absolute tallies, as recomputed
// from scratch over the whole window. Distinct from
// ContributeGlobalPattern's incremental path: the universal miner
// re-derives the true distinct-group count every sweep, so adding a delta
// would compound the same groups on every run.
func (s *Store) SetGlobalPattern(ctx context.Context, kind, pattern string, groupCount, hitCount int) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO global_patterns (kind, pattern, group_count, hit_count, updated_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (kind, pattern) DO UPDATE SET
			group_count = EXCLUDED.group_count,
			hit_count   = EXCLUDED.hit_count,
			updated_at  = now()
	`, kind, pattern, groupCount, hitCount)
	return err
}

// GlobalPattern is one row of the shared library.
type GlobalPattern struct {
	Kind       string
	Pattern    string
	GroupCount int
	HitCount   int
	FirstSeen  time.Time
}

// ListGlobalPatterns returns the strongest shared patterns — those seen
// independently by the most distinct groups.
func (s *Store) ListGlobalPatterns(ctx context.Context, kind string, minGroups, limit int) ([]GlobalPattern, error) {
	if limit <= 0 {
		limit = 25
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT kind, pattern, group_count, hit_count, first_seen
		FROM global_patterns
		WHERE kind = $1 AND group_count >= $2
		ORDER BY group_count DESC, hit_count DESC
		LIMIT $3
	`, kind, minGroups, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []GlobalPattern
	for rows.Next() {
		var p GlobalPattern
		if err := rows.Scan(&p.Kind, &p.Pattern, &p.GroupCount, &p.HitCount, &p.FirstSeen); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// intervalArg renders a Go duration as a Postgres interval literal, so
// the window stays a bound parameter rather than being interpolated into
// the SQL text.
func intervalArg(d time.Duration) string {
	return strconv.FormatInt(int64(d.Seconds()), 10) + " seconds"
}
