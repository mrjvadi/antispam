package pgstore

import (
	"context"
	"time"
)

// MuteEntry is one currently-active mute — backs /mutelist (plan 008 §8.3).
type MuteEntry struct {
	UserID    int64
	MutedBy   int64
	Reason    string
	ExpiresAt *time.Time
	CreatedAt time.Time
}

// RecordMute upserts an active-mute row — called by action-worker right
// after a successful ActionMute, defensively ensuring the group/user rows
// exist first (same reasoning as AddWarn: a mute can be the very first
// Postgres-visible interaction for a brand-new user).
func (s *Store) RecordMute(ctx context.Context, groupID, userID, mutedBy int64, reason string, expiresAt *time.Time) error {
	if err := s.UpsertGroup(ctx, groupID, "", ""); err != nil {
		return err
	}
	if err := s.UpsertUser(ctx, userID, "", "", "", false); err != nil {
		return err
	}
	if mutedBy != 0 {
		if err := s.UpsertUser(ctx, mutedBy, "", "", "", false); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO active_mutes (group_id, user_id, muted_by, reason, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (group_id, user_id) DO UPDATE SET
			muted_by = EXCLUDED.muted_by, reason = EXCLUDED.reason,
			expires_at = EXCLUDED.expires_at, created_at = now()
	`, groupID, userID, nullInt64(mutedBy), nullString(reason), expiresAt)
	return err
}

// ClearMute removes an active-mute row — called by action-worker after a
// successful unmute (ActionUnlock), ban, or kick (removal from the group
// makes "muted" moot). No-op, not an error, when the user wasn't muted.
func (s *Store) ClearMute(ctx context.Context, groupID, userID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM active_mutes WHERE group_id = $1 AND user_id = $2`, groupID, userID)
	return err
}

// CountActiveMutes is a cheap count for /panel's «لیست‌ها» stats header
// (2026-08-29) — the real, unbounded total, unlike ListActiveMutes'
// listedUsersLimit-capped rows.
func (s *Store) CountActiveMutes(ctx context.Context, groupID int64) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM active_mutes WHERE group_id = $1`, groupID).Scan(&count)
	return count, err
}

// ListActiveMutes returns a group's currently-muted users, most-recently
// muted first, capped at limit.
func (s *Store) ListActiveMutes(ctx context.Context, groupID int64, limit int) ([]MuteEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, muted_by, reason, expires_at, created_at
		FROM active_mutes
		WHERE group_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, groupID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []MuteEntry
	for rows.Next() {
		var e MuteEntry
		var mutedBy *int64
		var reason *string
		if err := rows.Scan(&e.UserID, &mutedBy, &reason, &e.ExpiresAt, &e.CreatedAt); err != nil {
			return nil, err
		}
		if mutedBy != nil {
			e.MutedBy = *mutedBy
		}
		if reason != nil {
			e.Reason = *reason
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
