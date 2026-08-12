package pgstore

import (
	"context"
	"time"
)

// VerifiedUser is one global verification record (plan 008 §9.2).
type VerifiedUser struct {
	UserID        int64
	Method        string
	SourceGroupID int64
	VerifiedAt    time.Time
	ExpiresAt     *time.Time
}

// MarkVerified records that userID passed a captcha with global
// verification enabled — upserts so re-verifying (e.g. after a prior
// verification expired) simply refreshes the row instead of erroring.
// sourceGroupID is which group's captcha produced this, kept for audit/
// stats only; it never scopes who gets to trust the record.
func (s *Store) MarkVerified(ctx context.Context, userID int64, method string, sourceGroupID int64, expiresAt *time.Time) error {
	if err := s.UpsertUser(ctx, userID, "", "", "", false); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO verified_users (user_id, method, source_group_id, verified_at, expires_at, revoked_at, revoked_by)
		VALUES ($1, $2, $3, now(), $4, NULL, NULL)
		ON CONFLICT (user_id) DO UPDATE SET
			method = EXCLUDED.method, source_group_id = EXCLUDED.source_group_id,
			verified_at = now(), expires_at = EXCLUDED.expires_at,
			revoked_at = NULL, revoked_by = NULL
	`, userID, method, nullInt64(sourceGroupID), expiresAt)
	return err
}

// IsVerified reports whether userID currently holds a live (not revoked,
// not expired) global verification.
func (s *Store) IsVerified(ctx context.Context, userID int64) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM verified_users
			WHERE user_id = $1 AND revoked_at IS NULL
			  AND (expires_at IS NULL OR expires_at > now())
		)
	`, userID).Scan(&exists)
	return exists, err
}

// RevokeVerification marks userID's verification as revoked by revokedBy —
// idempotent (revoking an already-revoked or nonexistent record is a no-op,
// not an error), matching ClearMute's convention.
func (s *Store) RevokeVerification(ctx context.Context, userID, revokedBy int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE verified_users SET revoked_at = now(), revoked_by = $2
		WHERE user_id = $1 AND revoked_at IS NULL
	`, userID, nullInt64(revokedBy))
	return err
}

// CountVerified backs /verifystats — a simple global count of currently
// live verifications, no per-group breakdown (the record itself isn't
// group-scoped).
func (s *Store) CountVerified(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM verified_users
		WHERE revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())
	`).Scan(&n)
	return n, err
}
