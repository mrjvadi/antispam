package integration_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// TestRemoveFromBlacklistReversesAddToBlacklist covers the 2026-08-28 fix:
// /globalunban had no matching removal for AddToBlacklist at all, so a
// globally-unbanned user kept getting caught by IsBlacklisted's join-time
// and message-time checks forever. RemoveFromBlacklist is a soft-delete
// (is_active = false, matching how IsBlacklisted/ListBlacklist already
// gate on is_active rather than row presence) — this pins the full
// round-trip: banned -> IsBlacklisted true -> removed -> IsBlacklisted
// false, and confirms the row itself survives (audit trail preserved,
// not a hard DELETE).
func TestRemoveFromBlacklistReversesAddToBlacklist(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	if err := pg.Ping(context.Background()); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}
	db := rawPG(t)

	ctx := context.Background()
	userID := int64(938271650) // never seen before
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM blacklist WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	require.NoError(t, pg.AddToBlacklist(ctx, userID, 0, "test global ban for removal round-trip", "", nil))

	banned, err := pg.IsBlacklisted(ctx, userID)
	require.NoError(t, err)
	require.True(t, banned, "user must be reported blacklisted right after AddToBlacklist")

	require.NoError(t, pg.RemoveFromBlacklist(ctx, userID))

	banned, err = pg.IsBlacklisted(ctx, userID)
	require.NoError(t, err)
	require.False(t, banned, "user must no longer be reported blacklisted after RemoveFromBlacklist")

	// Soft-delete: the row itself (reason, banned_by, created_at — the
	// audit trail) must still exist, just deactivated, not hard-deleted.
	var isActive bool
	var reason string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT is_active, reason FROM blacklist WHERE user_id = $1`, userID).Scan(&isActive, &reason))
	require.False(t, isActive, "RemoveFromBlacklist must clear is_active, not delete the row")
	require.Equal(t, "test global ban for removal round-trip", reason, "the original ban's reason must survive a soft-delete")
}

// TestRemoveFromBlacklistNeverBannedUserIsNoop guards the idempotent-removal
// convention every other "undo" call in this codebase follows (RemoveExemption,
// RemoveLatestWarn): calling RemoveFromBlacklist for a user who was never
// blacklisted must not error.
func TestRemoveFromBlacklistNeverBannedUserIsNoop(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	if err := pg.Ping(context.Background()); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}

	err = pg.RemoveFromBlacklist(context.Background(), int64(918273645))
	require.NoError(t, err, "RemoveFromBlacklist against a never-blacklisted user must be a no-op, not an error")
}
