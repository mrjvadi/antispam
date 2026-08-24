package pgstore

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// tabchi.go backs the Tabchi (تبچی) detection registry — see
// db/migrations/024_tabchi.sql for what a Tabchi is and why counting
// cross-group repeats alone is not a usable signal.

// Tabchi status values. A suspect only ever leaves "confirmed"/"cleared"
// by an explicit admin decision — automatic scoring can promote
// watching→confirmed, never demote, so an admin's judgement is never
// silently undone by later traffic.
const (
	TabchiWatching  = "watching"
	TabchiConfirmed = "confirmed"
	TabchiCleared   = "cleared"
)

// Tabchi evidence kinds. The first three are per-message ad evidence and
// feed the ratio; the last two are one-shot profile/trap signals.
const (
	TabchiEvidenceCrossGroup   = "cross_group"
	TabchiEvidenceLinkSpam     = "link_spam"
	TabchiEvidenceForwarded    = "forwarded"
	TabchiEvidenceBioLink      = "bio_link"
	TabchiEvidenceHoneypotJoin = "honeypot_join"
)

// TabchiThresholds tunes ScoreTabchi. Defaults live in
// DefaultTabchiThresholds; every field is deliberately configurable
// because the right values are an operational judgement that can only be
// made against real traffic, not decided up front.
type TabchiThresholds struct {
	// MinMessages is how many messages a user must have sent overall
	// before their ad ratio counts for anything. Without this a
	// brand-new account whose single message happens to be an ad scores
	// a perfect 100% ratio and is confirmed instantly — the single most
	// dangerous false positive this whole system can produce.
	MinMessages int64
	// MinGroups is how many DISTINCT ad-restrictive groups must have
	// seen ad evidence. One group is never a campaign, however
	// promotional the message.
	MinGroups int64
	// WatchScore/ConfirmScore are the two decision points.
	WatchScore   float64
	ConfirmScore float64
}

func DefaultTabchiThresholds() TabchiThresholds {
	return TabchiThresholds{
		MinMessages:  10,
		MinGroups:    2,
		WatchScore:   50,
		ConfirmScore: 80,
	}
}

// TabchiState is a suspect's current derived state.
type TabchiState struct {
	UserID      int64
	Status      string
	Score       float64
	AdMessages  int64
	GroupsHit   int64
	BioLink     bool
	HoneypotHit bool
	Reason      string
	FirstSeenAt time.Time
	ConfirmedAt *time.Time
}

// TabchiTally is the raw evidence roll-up ScoreTabchi turns into a score.
type TabchiTally struct {
	AdMessages    int64
	GroupsHit     int64
	BioLink       bool
	HoneypotHit   bool
	TotalMessages int64 // from user_behavior_profiles — the ratio's denominator
}

// ScoreTabchi is the whole detection model, kept as a pure function so it
// is directly unit-testable without a database (prog.md §23: explainable,
// not a black box).
//
// The ratio term is what separates a Tabchi from a real user: an account
// whose messages are almost entirely ads scores near the full 60, while
// someone with a large body of ordinary conversation who occasionally
// posts an announcement scores near zero on it no matter how many groups
// they posted in. Breadth alone is deliberately capped at 30 — below
// ConfirmScore — so no amount of group-hopping can confirm a suspect that
// the ratio does not also condemn.
func ScoreTabchi(t TabchiTally, th TabchiThresholds) (score float64, status string) {
	if t.TotalMessages >= th.MinMessages && t.AdMessages > 0 {
		ratio := float64(t.AdMessages) / float64(t.TotalMessages)
		if ratio > 1 {
			ratio = 1 // ad evidence can outrun the sampled message counter
		}
		score += ratio * 60
	}

	breadth := t.GroupsHit
	if breadth > 10 {
		breadth = 10
	}
	score += float64(breadth) * 3

	if t.BioLink {
		score += 25
	}
	if t.HoneypotHit {
		score += 40
	}

	// A campaign needs more than one venue, whatever else is true — a
	// link in a bio plus one ad in one group must never be enough.
	if t.GroupsHit < th.MinGroups {
		return score, ""
	}
	switch {
	case score >= th.ConfirmScore:
		return score, TabchiConfirmed
	case score >= th.WatchScore:
		return score, TabchiWatching
	}
	return score, ""
}

// RecordTabchiEvidence appends one piece of evidence, re-derives the
// suspect's whole tally from the evidence table (never from incrementing
// counters, so a redelivered NATS message can't inflate a score), and
// re-scores. Returns the resulting state and whether this call is what
// promoted the suspect to confirmed — the caller uses that edge to fan
// out enforcement exactly once, rather than on every subsequent message.
//
// A user already confirmed or cleared is a no-op: their status is an
// admin-owned decision, and skipping them also bounds evidence growth for
// the most prolific offenders.
func (s *Store) RecordTabchiEvidence(ctx context.Context, userID int64, kind string, groupID int64, detail string, th TabchiThresholds) (state TabchiState, newlyConfirmed bool, err error) {
	if userID == 0 {
		return TabchiState{}, false, errors.New("pgstore: tabchi evidence needs a user id")
	}
	if err := s.UpsertUser(ctx, userID, "", "", "", false); err != nil {
		return TabchiState{}, false, err
	}

	var prevStatus string
	err = s.db.QueryRowContext(ctx, `SELECT status FROM tabchi_suspects WHERE user_id = $1`, userID).Scan(&prevStatus)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return TabchiState{}, false, err
	}
	if prevStatus == TabchiConfirmed || prevStatus == TabchiCleared {
		return TabchiState{UserID: userID, Status: prevStatus}, false, nil
	}

	var groupArg any
	if groupID != 0 {
		groupArg = groupID
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO tabchi_evidence (user_id, kind, group_id, detail) VALUES ($1, $2, $3, $4)`,
		userID, kind, groupArg, detail); err != nil {
		return TabchiState{}, false, err
	}

	tally, err := s.tabchiTally(ctx, userID)
	if err != nil {
		return TabchiState{}, false, err
	}
	score, status := ScoreTabchi(tally, th)
	if status == "" {
		// Scored below the watch line — evidence is kept (it may cross
		// the line later) but no suspect row is created yet.
		return TabchiState{UserID: userID, Score: score, AdMessages: tally.AdMessages, GroupsHit: tally.GroupsHit}, false, nil
	}

	var confirmedAt any
	if status == TabchiConfirmed {
		confirmedAt = time.Now().UTC()
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO tabchi_suspects (user_id, status, score, ad_messages, groups_hit, bio_link, honeypot_hit, reason, confirmed_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())
		ON CONFLICT (user_id) DO UPDATE SET
			status = EXCLUDED.status,
			score = EXCLUDED.score,
			ad_messages = EXCLUDED.ad_messages,
			groups_hit = EXCLUDED.groups_hit,
			bio_link = EXCLUDED.bio_link,
			honeypot_hit = EXCLUDED.honeypot_hit,
			reason = EXCLUDED.reason,
			confirmed_at = COALESCE(tabchi_suspects.confirmed_at, EXCLUDED.confirmed_at),
			updated_at = now()
	`, userID, status, score, tally.AdMessages, tally.GroupsHit, tally.BioLink, tally.HoneypotHit, kind, confirmedAt); err != nil {
		return TabchiState{}, false, err
	}

	return TabchiState{
			UserID: userID, Status: status, Score: score,
			AdMessages: tally.AdMessages, GroupsHit: tally.GroupsHit,
			BioLink: tally.BioLink, HoneypotHit: tally.HoneypotHit, Reason: kind,
		},
		status == TabchiConfirmed && prevStatus != TabchiConfirmed,
		nil
}

// tabchiTally re-derives a user's evidence roll-up from scratch. Both
// counts come from tabchi_evidence itself rather than a running counter,
// so the numbers can never drift from the rows an admin can actually read
// back — and an at-least-once redelivery of the same signal costs one
// duplicate evidence row, not a permanently inflated score.
func (s *Store) tabchiTally(ctx context.Context, userID int64) (TabchiTally, error) {
	var t TabchiTally
	err := s.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE kind IN ('cross_group','link_spam','forwarded')),
			COUNT(DISTINCT group_id) FILTER (WHERE kind IN ('cross_group','link_spam','forwarded')),
			COALESCE(bool_or(kind = 'bio_link'), false),
			COALESCE(bool_or(kind = 'honeypot_join'), false)
		FROM tabchi_evidence WHERE user_id = $1
	`, userID).Scan(&t.AdMessages, &t.GroupsHit, &t.BioLink, &t.HoneypotHit)
	if err != nil {
		return TabchiTally{}, err
	}
	// total_messages is behavior-analyzer's own aggregate. A user with no
	// profile row yet simply has 0, which the MinMessages gate then treats
	// as "not enough data to judge" — the safe direction.
	err = s.db.QueryRowContext(ctx,
		`SELECT total_messages FROM user_behavior_profiles WHERE user_id = $1`, userID).Scan(&t.TotalMessages)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return TabchiTally{}, err
	}
	return t, nil
}

// TabchiStatus returns a user's current status, or "" when they have
// never been flagged. The hot path (every join, every message in a group
// with BlockTabchi on) — deliberately a single indexed primary-key
// lookup.
func (s *Store) TabchiStatus(ctx context.Context, userID int64) (string, error) {
	var status string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM tabchi_suspects WHERE user_id = $1`, userID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return status, nil
}

// SetTabchiStatus is the manual admin override — the only way into
// "cleared", and the only way out of "confirmed".
func (s *Store) SetTabchiStatus(ctx context.Context, userID int64, status string, resolvedBy int64) error {
	if err := s.UpsertUser(ctx, userID, "", "", "", false); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO tabchi_suspects (user_id, status, resolved_by, reason, updated_at)
		VALUES ($1, $2, $3, 'manual', now())
		ON CONFLICT (user_id) DO UPDATE SET
			status = EXCLUDED.status, resolved_by = EXCLUDED.resolved_by, updated_at = now()
	`, userID, status, resolvedBy)
	return err
}

// ListTabchiSuspects backs the admin review surface.
func (s *Store) ListTabchiSuspects(ctx context.Context, status string, limit int) ([]TabchiState, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, status, score, ad_messages, groups_hit, bio_link, honeypot_hit, reason, first_seen_at, confirmed_at
		FROM tabchi_suspects WHERE ($1 = '' OR status = $1)
		ORDER BY score DESC, updated_at DESC LIMIT $2
	`, status, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TabchiState
	for rows.Next() {
		var st TabchiState
		if err := rows.Scan(&st.UserID, &st.Status, &st.Score, &st.AdMessages, &st.GroupsHit,
			&st.BioLink, &st.HoneypotHit, &st.Reason, &st.FirstSeenAt, &st.ConfirmedAt); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}
