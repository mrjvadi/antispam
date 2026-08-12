package pgstore

import (
	"context"
	"database/sql"
	"time"
)

// AddPoints appends one ledger row and keeps points_balance in sync inside
// the same transaction (plan 008 §14.1: ledger append-only, balance a
// separate materialized aggregate). source is "message" | "checkin" |
// "manual"; actorID is only set for manual admin adjustments.
func (s *Store) AddPoints(ctx context.Context, groupID, userID int64, points int, source, reason string, actorID int64) error {
	if err := s.UpsertGroup(ctx, groupID, "", ""); err != nil {
		return err
	}
	if err := s.UpsertUser(ctx, userID, "", "", "", false); err != nil {
		return err
	}
	if actorID != 0 {
		if err := s.UpsertUser(ctx, actorID, "", "", "", false); err != nil {
			return err
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO points_ledger (group_id, user_id, points, reason, source, actor_id)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, groupID, userID, points, nullString(reason), source, nullInt64(actorID)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO points_balance (group_id, user_id, balance, updated_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (group_id, user_id) DO UPDATE SET
			balance = points_balance.balance + $3, updated_at = now()
	`, groupID, userID, points); err != nil {
		return err
	}
	return tx.Commit()
}

// GetPointsBalance returns 0 for a user with no ledger activity — not an error.
func (s *Store) GetPointsBalance(ctx context.Context, groupID, userID int64) (int64, error) {
	var balance int64
	err := s.db.QueryRowContext(ctx, `
		SELECT balance FROM points_balance WHERE group_id = $1 AND user_id = $2
	`, groupID, userID).Scan(&balance)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return balance, err
}

// TryCheckin claims today's daily sign-in for (groupID, userID) — the
// (group_id, user_id, day) primary key is the idempotency guard itself,
// so this is a plain insert-or-detect-conflict, not a check-then-write
// race. Returns claimed=false when today's checkin already happened.
func (s *Store) TryCheckin(ctx context.Context, groupID, userID int64) (claimed bool, err error) {
	if err := s.UpsertGroup(ctx, groupID, "", ""); err != nil {
		return false, err
	}
	if err := s.UpsertUser(ctx, userID, "", "", "", false); err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO points_checkins (group_id, user_id, day)
		VALUES ($1, $2, CURRENT_DATE)
		ON CONFLICT DO NOTHING
	`, groupID, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// LeaderboardEntry is one row of a /leaderboard reply.
type LeaderboardEntry struct {
	UserID int64
	Points int64
}

// GetLeaderboard returns the top entries by points. since == nil means
// all-time (reads the materialized points_balance directly); since set
// sums points_ledger from that time forward, since a windowed leaderboard
// has no separate materialized aggregate this pass (plan 008 §14.1 lists
// daily/weekly/monthly, but doesn't require them to be pre-aggregated —
// summing the ledger for a bounded recent window is correct and simple;
// a materialized rollup is a follow-up if this ever needs to scale past a
// group's realistic message volume).
func (s *Store) GetLeaderboard(ctx context.Context, groupID int64, since *time.Time, limit int) ([]LeaderboardEntry, error) {
	var rows interface {
		Close() error
		Next() bool
		Scan(...any) error
		Err() error
	}
	var err error
	if since == nil {
		rows, err = s.db.QueryContext(ctx, `
			SELECT user_id, balance FROM points_balance
			WHERE group_id = $1 ORDER BY balance DESC LIMIT $2
		`, groupID, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT user_id, SUM(points) AS total FROM points_ledger
			WHERE group_id = $1 AND created_at >= $2
			GROUP BY user_id ORDER BY total DESC LIMIT $3
		`, groupID, *since, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LeaderboardEntry
	for rows.Next() {
		var e LeaderboardEntry
		if err := rows.Scan(&e.UserID, &e.Points); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
