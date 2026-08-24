package pgstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/lib/pq"
)

// BehaviorProfile mirrors user_behavior_profiles — a user's global,
// cross-group aggregate (plan 008 §7.4).
type BehaviorProfile struct {
	UserID          int64
	GlobalRiskScore float64
	TrustScore      float64
	TotalMessages   int64
	TotalViolations int64
	TotalGroupsSeen int64
	FirstSeenAt     time.Time
	LastSeenAt      time.Time
	ModelVersion    string
}

// GroupBehavior mirrors user_group_behavior — one row per (user, group).
type GroupBehavior struct {
	UserID          int64
	GroupID         int64
	MessageCount    int64
	ViolationCount  int64
	WarnCount       int64
	BanCount        int64
	CaptchaFailures int64
	RiskScore       float64
	FirstSeenAt     time.Time
	LastSeenAt      time.Time
}

// BehaviorIncident mirrors behavior_incidents — one recorded signal worth
// keeping beyond the rolling aggregates (anything above the plain
// "message_seen" cardinality).
type BehaviorIncident struct {
	ID          int64
	UserID      int64
	GroupID     int64
	SignalType  string
	Severity    int
	Confidence  *float64
	RuleName    string
	EvidenceRef string
	CreatedAt   time.Time
}

// riskScoreCap bounds global_risk_score/risk_score (plan 008 §7.4:
// "versioned and explainable", not an unbounded runaway number) — a plain
// sum of incident weights, capped, is v1's whole model. Trust score has no
// defined formula in the plan and is left at 0 (unused placeholder) rather
// than guessed at; a real trust model is a follow-up, not built here.
//
// Explicitly float64, not a bare untyped constant: both columns this caps
// (global_risk_score, risk_score) are DOUBLE PRECISION and sig.Weight is
// already float64 — passed alongside it as the second argument to SQL's
// LEAST($2, $3) below, an untyped constant boxed into database/sql's
// []any args defaults to Go's int, and lib/pq couldn't resolve a
// consistent type for that expression against a double precision column
// ("column \"global_risk_score\" is of type double precision but
// expression is of type text" — a real bug found live 2026-08-13, since
// every RecordBehaviorIncident call has been failing this way since the
// table was created; risk scores have never actually been persisted).
const riskScoreCap float64 = 100
const behaviorModelVersion = "v1"

// RecordBehaviorMessage is the cheap, extremely-high-volume path for a
// plain "message_seen" signal — bumps message counters only, never writes
// a behavior_incidents row (that table is for signals worth reviewing
// individually, not a mirror of every message).
func (s *Store) RecordBehaviorMessage(ctx context.Context, userID, groupID int64) error {
	if err := s.UpsertUser(ctx, userID, "", "", "", false); err != nil {
		return err
	}

	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO user_behavior_profiles (user_id, total_messages, first_seen_at, last_seen_at, model_version, updated_at)
		VALUES ($1, 1, now(), now(), $2, now())
		ON CONFLICT (user_id) DO UPDATE SET
			total_messages = user_behavior_profiles.total_messages + 1,
			last_seen_at = now(), updated_at = now()
	`, userID, behaviorModelVersion); err != nil {
		return err
	}

	if groupID != 0 {
		if err := s.UpsertGroup(ctx, groupID, "", ""); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO user_group_behavior (user_id, group_id, message_count, first_seen_at, last_seen_at)
			VALUES ($1, $2, 1, now(), now())
			ON CONFLICT (user_id, group_id) DO UPDATE SET
				message_count = user_group_behavior.message_count + 1, last_seen_at = now()
		`, userID, groupID); err != nil {
			return err
		}
	}

	return s.bumpBehaviorDaily(ctx, userID, groupID, "message_count", 1)
}

// BehaviorMessageEntry is one "message_seen" sighting for
// RecordBehaviorMessagesBatch — the caller aggregates raw per-message
// events into one entry per (user, group) pair with Count set to how many
// messages that pair saw in this batch window, rather than passing one
// entry per message.
type BehaviorMessageEntry struct {
	UserID  int64
	GroupID int64 // 0 = no group context (mirrors RecordBehaviorMessage)
	Count   int64
}

// RecordBehaviorMessagesBatch is RecordBehaviorMessage's bulk equivalent
// (found 2026-08-17 via a load test: message_seen is behavior-analyzer's
// highest-volume signal by far — every message, not just flagged ones —
// and RecordBehaviorMessage's per-message shape costs up to 6 sequential
// Postgres round trips; under sustained load this was the single slowest
// consumer in the entire pipeline, falling behind every other service by
// a wide margin). Fixed cost of ~5 round trips *regardless of batch size*
// — an array-parameter unnest() bulk upsert per table, aggregated in Go
// first so each user/pair appears at most once per statement. Same
// column-by-column behavior as N calls to RecordBehaviorMessage, just
// batched; no behavior change for any caller of the single-message path.
func (s *Store) RecordBehaviorMessagesBatch(ctx context.Context, entries []BehaviorMessageEntry) error {
	if len(entries) == 0 {
		return nil
	}

	type userGroup struct{ user, group int64 }
	userTotals := map[int64]int64{}
	groupTotals := map[userGroup]int64{}
	groupSeen := map[int64]struct{}{}

	for _, e := range entries {
		userTotals[e.UserID] += e.Count
		if e.GroupID != 0 {
			groupTotals[userGroup{e.UserID, e.GroupID}] += e.Count
			groupSeen[e.GroupID] = struct{}{}
		}
	}

	userIDs := make([]int64, 0, len(userTotals))
	userCounts := make([]int64, 0, len(userTotals))
	for id, c := range userTotals {
		userIDs = append(userIDs, id)
		userCounts = append(userCounts, c)
	}

	// 1. FK-satisfy every user row — same never-blank-a-known-value
	// convention as UpsertUser, batched via ON CONFLICT DO NOTHING (a
	// message_seen sighting never carries a username/name to write).
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO users (id, is_bot)
		SELECT u, false FROM unnest($1::bigint[]) AS t(u)
		ON CONFLICT (id) DO NOTHING
	`, pq.Array(userIDs)); err != nil {
		return fmt.Errorf("batch upsert users: %w", err)
	}

	// 2. FK-satisfy every group row seen in this batch.
	if len(groupSeen) > 0 {
		groupIDs := make([]int64, 0, len(groupSeen))
		for id := range groupSeen {
			groupIDs = append(groupIDs, id)
		}
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO groups (id)
			SELECT g FROM unnest($1::bigint[]) AS t(g)
			ON CONFLICT (id) DO NOTHING
		`, pq.Array(groupIDs)); err != nil {
			return fmt.Errorf("batch upsert groups: %w", err)
		}
	}

	// 3. user_behavior_profiles.total_messages — one row per user.
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO user_behavior_profiles (user_id, total_messages, first_seen_at, last_seen_at, model_version, updated_at)
		SELECT u, c, now(), now(), $3, now()
		FROM unnest($1::bigint[], $2::bigint[]) AS t(u, c)
		ON CONFLICT (user_id) DO UPDATE SET
			total_messages = user_behavior_profiles.total_messages + EXCLUDED.total_messages,
			last_seen_at = now(), updated_at = now()
	`, pq.Array(userIDs), pq.Array(userCounts), behaviorModelVersion); err != nil {
		return fmt.Errorf("batch bump user_behavior_profiles: %w", err)
	}

	// 4. user_group_behavior.message_count — one row per (user, group).
	var groupUsers, groupGroups, groupCounts []int64
	if len(groupTotals) > 0 {
		groupUsers = make([]int64, 0, len(groupTotals))
		groupGroups = make([]int64, 0, len(groupTotals))
		groupCounts = make([]int64, 0, len(groupTotals))
		for k, c := range groupTotals {
			groupUsers = append(groupUsers, k.user)
			groupGroups = append(groupGroups, k.group)
			groupCounts = append(groupCounts, c)
		}
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO user_group_behavior (user_id, group_id, message_count, first_seen_at, last_seen_at)
			SELECT u, g, c, now(), now()
			FROM unnest($1::bigint[], $2::bigint[], $3::bigint[]) AS t(u, g, c)
			ON CONFLICT (user_id, group_id) DO UPDATE SET
				message_count = user_group_behavior.message_count + EXCLUDED.message_count,
				last_seen_at = now()
		`, pq.Array(groupUsers), pq.Array(groupGroups), pq.Array(groupCounts)); err != nil {
			return fmt.Errorf("batch bump user_group_behavior: %w", err)
		}
	}

	// 5. behavior_daily.message_count — the global (group_id IS NULL) row
	// per user, plus the per-group row for every (user, group) pair. Same
	// ON CONFLICT (day, user_id, COALESCE(group_id, 0)) target
	// bumpBehaviorDaily already relies on.
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO behavior_daily (day, user_id, group_id, message_count)
		SELECT CURRENT_DATE, u, NULL, c
		FROM unnest($1::bigint[], $2::bigint[]) AS t(u, c)
		ON CONFLICT (day, user_id, COALESCE(group_id, 0)) DO UPDATE SET
			message_count = behavior_daily.message_count + EXCLUDED.message_count
	`, pq.Array(userIDs), pq.Array(userCounts)); err != nil {
		return fmt.Errorf("batch bump behavior_daily (global): %w", err)
	}
	if len(groupTotals) > 0 {
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO behavior_daily (day, user_id, group_id, message_count)
			SELECT CURRENT_DATE, u, g, c
			FROM unnest($1::bigint[], $2::bigint[], $3::bigint[]) AS t(u, g, c)
			ON CONFLICT (day, user_id, COALESCE(group_id, 0)) DO UPDATE SET
				message_count = behavior_daily.message_count + EXCLUDED.message_count
		`, pq.Array(groupUsers), pq.Array(groupGroups), pq.Array(groupCounts)); err != nil {
			return fmt.Errorf("batch bump behavior_daily (per-group): %w", err)
		}
	}

	return nil
}

// RecordBehaviorIncident bumps violation counters, nudges the explainable
// risk score by weight (capped, never decreasing here — decay is a
// follow-up, not guessed at), and inserts a behavior_incidents row.
// evidenceRef is an opaque pointer into an existing evidence store
// (violation_evidence/review_queue) — this table never duplicates content.
func (s *Store) RecordBehaviorIncident(ctx context.Context, sig BehaviorIncidentInput) error {
	if err := s.UpsertUser(ctx, sig.UserID, "", "", "", false); err != nil {
		return err
	}

	// $2/$3 are explicitly cast to double precision — a real live bug
	// (2026-08-13): without a surrounding column/operator to infer a type
	// from, Postgres resolves LEAST($2, $3)'s arguments to "unknown"
	// (defaulting toward text), regardless of what Go type the driver
	// actually sent for $3 (giving riskScoreCap an explicit float64 type,
	// the first fix attempted, was not sufficient on its own — confirmed
	// by reproducing this exact query manually via psql PREPARE with
	// explicit param types, which succeeded, versus letting Postgres
	// infer them, which failed with the same "column ... is of type
	// double precision but expression is of type text" error every
	// single RecordBehaviorIncident call has hit since this table was
	// created). Every risk score has been silently failing to persist.
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO user_behavior_profiles (user_id, global_risk_score, total_violations, first_seen_at, last_seen_at, model_version, updated_at)
		VALUES ($1, LEAST($2::double precision, $3::double precision), 1, now(), now(), $4, now())
		ON CONFLICT (user_id) DO UPDATE SET
			global_risk_score = LEAST(user_behavior_profiles.global_risk_score + $2::double precision, $3::double precision),
			total_violations = user_behavior_profiles.total_violations + 1,
			last_seen_at = now(), updated_at = now()
	`, sig.UserID, sig.Weight, riskScoreCap, behaviorModelVersion); err != nil {
		return err
	}

	if sig.GroupID != 0 {
		if err := s.UpsertGroup(ctx, sig.GroupID, "", ""); err != nil {
			return err
		}
		warnDelta, banDelta, captchaDelta := 0, 0, 0
		switch sig.SignalType {
		case "warn_received":
			warnDelta = 1
		case "ban_received":
			banDelta = 1
		case "captcha_failed":
			captchaDelta = 1
		}
		// Same explicit-cast fix as the global_risk_score query above —
		// $6/$7 need double precision, not Postgres's own guess.
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO user_group_behavior (user_id, group_id, violation_count, warn_count, ban_count, captcha_failures, risk_score, first_seen_at, last_seen_at)
			VALUES ($1, $2, 1, $3, $4, $5, LEAST($6::double precision, $7::double precision), now(), now())
			ON CONFLICT (user_id, group_id) DO UPDATE SET
				violation_count = user_group_behavior.violation_count + 1,
				warn_count = user_group_behavior.warn_count + $3,
				ban_count = user_group_behavior.ban_count + $4,
				captcha_failures = user_group_behavior.captcha_failures + $5,
				risk_score = LEAST(user_group_behavior.risk_score + $6::double precision, $7::double precision),
				last_seen_at = now()
		`, sig.UserID, sig.GroupID, warnDelta, banDelta, captchaDelta, sig.Weight, riskScoreCap); err != nil {
			return err
		}
	}

	var meta *string
	if sig.Metadata != nil {
		b, _ := json.Marshal(sig.Metadata)
		str := string(b)
		meta = &str
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO behavior_incidents (user_id, group_id, signal_type, severity, confidence, rule_name, evidence_ref, metadata, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
	`, sig.UserID, nullInt64(sig.GroupID), sig.SignalType, sig.Severity, sig.Confidence, nullString(sig.RuleName), nullString(sig.EvidenceRef), meta); err != nil {
		return err
	}

	return s.bumpBehaviorDaily(ctx, sig.UserID, sig.GroupID, dailyColumnFor(sig.SignalType), 1)
}

// BehaviorIncidentInput is RecordBehaviorIncident's parameter struct —
// named rather than positional since it has this many optional fields.
type BehaviorIncidentInput struct {
	UserID      int64
	GroupID     int64
	SignalType  string
	Weight      float64
	Severity    int
	Confidence  *float64
	RuleName    string
	EvidenceRef string
	Metadata    map[string]any
}

// dailyColumnFor maps a signal type to behavior_daily's bounded counter
// columns — signals with no matching column (e.g. warn_received/
// ban_received, already captured in user_group_behavior) bump nothing
// beyond message_count, which every RecordBehaviorMessage call already
// handles separately.
func dailyColumnFor(signalType string) string {
	switch signalType {
	case "flood_hit":
		return "flood_hits"
	case "link_spam", "duplicate_hit", "cross_group_campaign":
		return "spam_hits"
	case "nsfw_hit":
		return "nsfw_hits"
	case "raid_participant":
		return "joins"
	case "invite_abuse":
		return "invites"
	default:
		return ""
	}
}

// bumpBehaviorDaily upserts both the per-group row and the global
// (group_id IS NULL) row for today — column is a fixed, code-controlled
// string (never user input), so building the query with it is safe.
func (s *Store) bumpBehaviorDaily(ctx context.Context, userID, groupID int64, column string, delta int) error {
	if column == "" {
		return nil
	}
	query := `
		INSERT INTO behavior_daily (day, user_id, group_id, ` + column + `)
		VALUES (CURRENT_DATE, $1, $2, $3)
		ON CONFLICT (day, user_id, COALESCE(group_id, 0)) DO UPDATE SET
			` + column + ` = behavior_daily.` + column + ` + $3
	`
	if _, err := s.db.ExecContext(ctx, query, userID, nil, delta); err != nil {
		return err
	}
	if groupID == 0 {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, query, userID, groupID, delta); err != nil {
		return err
	}
	return nil
}

// GetUserBehaviorProfile returns nil, nil when the user has no behavior
// data yet (never seen a message_seen/incident signal) — not an error.
func (s *Store) GetUserBehaviorProfile(ctx context.Context, userID int64) (*BehaviorProfile, error) {
	var p BehaviorProfile
	err := s.db.QueryRowContext(ctx, `
		SELECT user_id, global_risk_score, trust_score, total_messages, total_violations,
		       total_groups_seen, first_seen_at, last_seen_at, model_version
		FROM user_behavior_profiles WHERE user_id = $1
	`, userID).Scan(&p.UserID, &p.GlobalRiskScore, &p.TrustScore, &p.TotalMessages, &p.TotalViolations,
		&p.TotalGroupsSeen, &p.FirstSeenAt, &p.LastSeenAt, &p.ModelVersion)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &p, nil
}

// GetUserGroupBehavior returns nil, nil when the pair has no rows yet.
func (s *Store) GetUserGroupBehavior(ctx context.Context, userID, groupID int64) (*GroupBehavior, error) {
	var g GroupBehavior
	err := s.db.QueryRowContext(ctx, `
		SELECT user_id, group_id, message_count, violation_count, warn_count, ban_count,
		       captcha_failures, risk_score, first_seen_at, last_seen_at
		FROM user_group_behavior WHERE user_id = $1 AND group_id = $2
	`, userID, groupID).Scan(&g.UserID, &g.GroupID, &g.MessageCount, &g.ViolationCount, &g.WarnCount,
		&g.BanCount, &g.CaptchaFailures, &g.RiskScore, &g.FirstSeenAt, &g.LastSeenAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &g, nil
}

// GetRecentIncidents backs /finduser's incident list (plan 008 §7.4) —
// most recent first, across every group the user has an incident in.
func (s *Store) GetRecentIncidents(ctx context.Context, userID int64, limit int) ([]BehaviorIncident, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, group_id, signal_type, severity, confidence, rule_name, evidence_ref, created_at
		FROM behavior_incidents WHERE user_id = $1
		ORDER BY created_at DESC LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []BehaviorIncident
	for rows.Next() {
		var inc BehaviorIncident
		var groupID *int64
		var ruleName, evidenceRef *string
		if err := rows.Scan(&inc.ID, &inc.UserID, &groupID, &inc.SignalType, &inc.Severity,
			&inc.Confidence, &ruleName, &evidenceRef, &inc.CreatedAt); err != nil {
			return nil, err
		}
		if groupID != nil {
			inc.GroupID = *groupID
		}
		if ruleName != nil {
			inc.RuleName = *ruleName
		}
		if evidenceRef != nil {
			inc.EvidenceRef = *evidenceRef
		}
		out = append(out, inc)
	}
	return out, rows.Err()
}
