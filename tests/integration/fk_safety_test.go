package integration_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// rawPG opens a direct connection for setup/teardown/assertions that
// pgstore's own API doesn't expose (raw column reads, test-row cleanup) —
// same DSN pgstore.New builds internally.
func rawPG(t *testing.T) *sql.DB {
	t.Helper()
	dsn := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		sharedcfg.Env("POSTGRES_HOST", "localhost"),
		sharedcfg.Env("POSTGRES_PORT", "5432"),
		sharedcfg.Env("POSTGRES_USER", "tgmod"),
		sharedcfg.Env("POSTGRES_PASSWORD", ""),
		sharedcfg.Env("POSTGRES_DB", "tgmod"),
		sharedcfg.Env("POSTGRES_SSLMODE", "disable"),
	)
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	if err := db.PingContext(context.Background()); err != nil {
		db.Close()
		t.Skipf("Postgres not reachable: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// TestUpsertGroupDoesNotBlankRealValues guards against a real regression:
// UpsertGroup used to unconditionally overwrite groups.title/username with
// whatever was passed, including empty strings from defensive "ensure this
// row exists" callers (AddWarn, AddToBlacklist, AddReviewQueueEntry) — so a
// group's real title/username got permanently blanked the first time any of
// those ran after the group's initial insert. The fix is
// COALESCE(NULLIF(EXCLUDED.x, ”), table.x): an empty incoming value keeps
// whatever is already stored.
func TestUpsertGroupDoesNotBlankRealValues(t *testing.T) {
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
	groupID := int64(-100900000042)
	t.Cleanup(func() { _, _ = db.ExecContext(ctx, `DELETE FROM groups WHERE id = $1`, groupID) })

	require.NoError(t, pg.UpsertGroup(ctx, groupID, "Real Title", "realuser"))

	// A defensive call with empty placeholders (the AddWarn/AddToBlacklist
	// pattern) must NOT blank the real values just stored.
	require.NoError(t, pg.UpsertGroup(ctx, groupID, "", ""))

	var title, username string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT title, username FROM groups WHERE id = $1`, groupID).Scan(&title, &username))
	require.Equal(t, "Real Title", title)
	require.Equal(t, "realuser", username)
}

// TestAddWarnAgainstNeverSeenUser guards against a real regression: /warn
// against a numeric user_id nobody had ever seen before failed its FK
// (warns.user_id REFERENCES users(id)) because resolveTarget accepts any
// raw numeric ID with no existence check and UpsertUser was never called
// from command-handler's warn path. AddWarn now defensively upserts the
// group and user first.
func TestAddWarnAgainstNeverSeenUser(t *testing.T) {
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
	groupID := int64(-100900000042)
	userID := int64(919283746) // never seen before
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM warns WHERE group_id = $1 AND user_id = $2`, groupID, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM groups WHERE id = $1`, groupID)
	})

	count, err := pg.AddWarn(ctx, groupID, userID, 0, "test warn against never-seen user")
	require.NoError(t, err, "AddWarn must not fail its FK against a never-before-seen user/group")
	require.Equal(t, int64(1), count)
}

// TestAddToBlacklistGlobalBanZeroBannedBy guards against a real regression:
// executeGlobalBan called AddToBlacklist with a literal 0 for bannedBy
// instead of routing it through nullInt64, and blacklist.banned_by
// REFERENCES users(id) is enforced whenever non-NULL — users(id)=0 can
// never exist (Telegram IDs are always positive), so every global-ban
// blacklist insert failed its FK silently. Global blacklisting had never
// worked. The fix passes nullInt64(bannedBy) so bannedBy=0 becomes a real
// SQL NULL, and defensively upserts the target user first.
func TestAddToBlacklistGlobalBanZeroBannedBy(t *testing.T) {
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
	userID := int64(928374651) // never seen before
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM blacklist WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	err = pg.AddToBlacklist(ctx, userID, 0, "test global ban, no banning admin id", "", nil)
	require.NoError(t, err, "AddToBlacklist must not fail its FK when bannedBy=0 (global-ban path)")

	var bannedBy *int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT banned_by FROM blacklist WHERE user_id = $1`, userID).Scan(&bannedBy))
	require.Nil(t, bannedBy, "bannedBy=0 must be stored as SQL NULL, not a dangling FK value")
}
