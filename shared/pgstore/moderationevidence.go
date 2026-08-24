package pgstore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/lib/pq"
)

// moderationevidence.go stores and mines what an admin's manual decision
// was about — see db/migrations/026_moderation_evidence.sql for why this
// exists and what it deliberately does not keep.

// ModerationEvidence is one manual admin action plus the derived features
// of the messages that prompted it.
type ModerationEvidence struct {
	GroupID   int64
	UserID    int64
	AdminID   int64
	Action    string
	BotMissed bool
	// Features mirrors []redisstore.MessageFeatures. Kept as a raw
	// json.RawMessage so pgstore does not import redisstore (a storage
	// package importing another storage package would be the first such
	// edge in this codebase) — the caller marshals, this stores.
	Features json.RawMessage
}

// RecordModerationEvidence writes one row. Best-effort by contract: the
// caller is a live admin command path and must never fail the admin's
// action because learning bookkeeping failed.
func (s *Store) RecordModerationEvidence(ctx context.Context, e ModerationEvidence) error {
	features := e.Features
	if len(features) == 0 {
		features = json.RawMessage("[]")
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO moderation_evidence (group_id, user_id, admin_id, action, bot_missed, features)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, e.GroupID, e.UserID, e.AdminID, e.Action, e.BotMissed, []byte(features))
	return err
}

// recentAutomatedActionWindow bounds how far back an automated action
// still counts as "the bot had already flagged this user", when deciding
// whether a manual action is a true §32.4 false negative or an admin
// escalating something the bot did catch.
const recentAutomatedActionWindow = 24 * time.Hour

// RecentAutomatedActionExists reports whether the bot itself acted against
// this user in this group recently — audit_log rows carrying a rule_name.
func (s *Store) RecentAutomatedActionExists(ctx context.Context, groupID, userID int64) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM audit_log
			WHERE group_id = $1 AND target_id = $2
			  AND rule_name IS NOT NULL AND rule_name <> ''
			  AND created_at >= now() - $3::interval
		)
	`, groupID, userID, intervalArg(recentAutomatedActionWindow)).Scan(&exists)
	return exists, err
}

// AdminActionedDomain is one domain that admins removed by hand, and how
// widely — the raw material for both the per-group blacklist suggestion
// (§32.4/§32.5) and the cross-group universal pattern (§32.8).
type AdminActionedDomain struct {
	Domain     string
	Hits       int
	UserCount  int
	GroupCount int
}

// GetAdminActionedDomains mines domains out of the features of manual
// moderation actions, per group. This is the half that can discover
// something NEW: unlike the audit_log domain miner (which only sees
// domains the link lock already blocked, and so can only re-confirm what
// the bot knew), these are domains a human judged worth acting on while
// the bot did nothing.
//
// botMissedOnly restricts to the strict §32.4 case; passing false also
// counts escalations of things the bot had already flagged.
func (s *Store) GetAdminActionedDomains(ctx context.Context, groupID int64, since time.Time, minHits int, botMissedOnly bool) ([]AdminActionedDomain, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT domain, COUNT(*) AS hits, COUNT(DISTINCT user_id) AS users
		FROM (
			SELECT me.user_id,
			       jsonb_array_elements_text(feat -> 'd') AS domain
			FROM moderation_evidence me,
			     LATERAL jsonb_array_elements(me.features) AS feat
			WHERE me.group_id = $1 AND me.created_at >= $2
			  AND (NOT $4 OR me.bot_missed)
			  AND jsonb_typeof(feat -> 'd') = 'array'
		) d
		WHERE domain <> ''
		GROUP BY domain
		HAVING COUNT(*) >= $3
		ORDER BY hits DESC
		LIMIT 20
	`, groupID, since, minHits, botMissedOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AdminActionedDomain
	for rows.Next() {
		var d AdminActionedDomain
		if err := rows.Scan(&d.Domain, &d.Hits, &d.UserCount); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// GetUniversalAdminActionedDomains answers the user's second question
// directly: "برای یادگیری‌های که برای همه‌ی گروه‌ها یکسان هست چیکار
// میکنی مثلا تبلیغات". Some advertising is advertising everywhere, and
// the strongest possible evidence of that is INDEPENDENT agreement —
// admins of many unrelated groups, who never coordinated, each deciding
// the same domain was worth removing by hand.
//
// prog.md §32.2 requires learning to be "primarily" per-group, and this
// respects that by demanding breadth (minGroups) before anything is
// treated as universal: a domain acted on in one group stays that group's
// business. Only the domain string and counts are ever produced — no
// group ids, users, or messages leave through this query.
//
// consentingGroupIDs is §32.8's "Must be: Opt-in" made literal, and is
// mandatory: this query only ever sees groups that switched
// ShareGlobalPatterns on. Found 2026-08-18 during a self-audit — the
// first version of this query scanned moderation_evidence fleet-wide,
// so a group that never consented still had its admins' decisions
// feeding the shared library. An empty list returns nothing rather than
// falling back to "everyone", so a lookup failure upstream can never
// silently re-open that hole.
func (s *Store) GetUniversalAdminActionedDomains(ctx context.Context, since time.Time, consentingGroupIDs []int64, minGroups, minHits int) ([]AdminActionedDomain, error) {
	if len(consentingGroupIDs) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT domain,
		       COUNT(*) AS hits,
		       COUNT(DISTINCT user_id) AS users,
		       COUNT(DISTINCT group_id) AS groups
		FROM (
			SELECT me.group_id, me.user_id,
			       jsonb_array_elements_text(feat -> 'd') AS domain
			FROM moderation_evidence me,
			     LATERAL jsonb_array_elements(me.features) AS feat
			WHERE me.created_at >= $1
			  AND me.group_id = ANY($4)
			  AND jsonb_typeof(feat -> 'd') = 'array'
		) d
		WHERE domain <> ''
		GROUP BY domain
		HAVING COUNT(DISTINCT group_id) >= $2 AND COUNT(*) >= $3
		ORDER BY groups DESC, hits DESC
		LIMIT 50
	`, since, minGroups, minHits, pq.Array(consentingGroupIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AdminActionedDomain
	for rows.Next() {
		var d AdminActionedDomain
		if err := rows.Scan(&d.Domain, &d.Hits, &d.UserCount, &d.GroupCount); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
