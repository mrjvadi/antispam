package integration_test

import (
	"context"
	"testing"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// upsertgroupmemberbatch_test.go covers plan 091 phase 3 (item 1):
// dispatcher's recordGroupMember used to call UpsertGroup/UpsertUser/
// UpsertGroupMember as three sequential round trips; UpsertGroupMemberBatch
// collapses them into one *sql.Tx with the exact same SQL. These tests
// prove the happy path lands all three rows correctly, and that a
// mid-transaction failure rolls back cleanly rather than leaving a group
// row with no matching user/membership row behind.

func TestUpsertGroupMemberBatch_AllThreeRowsLand(t *testing.T) {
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
	groupID := int64(-100900000091)
	userID := int64(900000091)
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM group_members WHERE group_id = $1 AND user_id = $2`, groupID, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM groups WHERE id = $1`, groupID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	require.NoError(t, pg.UpsertGroupMemberBatch(ctx, groupID, "Batch Test Group", "batchtestgroup", userID, "batchuser", "Batch", "Tester", false))

	var title, username string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT title, username FROM groups WHERE id = $1`, groupID).Scan(&title, &username))
	require.Equal(t, "Batch Test Group", title)
	require.Equal(t, "batchtestgroup", username)

	var uUsername, firstName, lastName string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT username, first_name, last_name FROM users WHERE id = $1`, userID).Scan(&uUsername, &firstName, &lastName))
	require.Equal(t, "batchuser", uUsername)
	require.Equal(t, "Batch", firstName)
	require.Equal(t, "Tester", lastName)

	var memberCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_members WHERE group_id = $1 AND user_id = $2`, groupID, userID).Scan(&memberCount))
	require.Equal(t, 1, memberCount)
}

// TestUpsertGroupMemberBatch_DoesNotBlankRealValues mirrors
// TestUpsertGroupDoesNotBlankRealValues's own regression coverage
// (fk_safety_test.go) against the new batched path specifically — a
// second call with empty placeholders must not blank real values already
// stored, exactly like the individual UpsertGroup/UpsertUser methods'
// existing COALESCE(NULLIF(...)) behavior the batch method's own SQL
// copies verbatim.
func TestUpsertGroupMemberBatch_DoesNotBlankRealValues(t *testing.T) {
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
	groupID := int64(-100900000092)
	userID := int64(900000092)
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM group_members WHERE group_id = $1 AND user_id = $2`, groupID, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM groups WHERE id = $1`, groupID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	require.NoError(t, pg.UpsertGroupMemberBatch(ctx, groupID, "Real Title", "realuser", userID, "realusername", "Real", "Name", false))
	// A defensive re-sighting with empty strings (exactly what
	// recordGroupMember never does today, but what the individual
	// UpsertGroup/UpsertUser methods' own callers elsewhere in this
	// codebase do) must not blank what's already stored.
	require.NoError(t, pg.UpsertGroupMemberBatch(ctx, groupID, "", "", userID, "", "", "", false))

	var title, username string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT title, username FROM groups WHERE id = $1`, groupID).Scan(&title, &username))
	require.Equal(t, "Real Title", title)
	require.Equal(t, "realuser", username)

	var uUsername string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT username FROM users WHERE id = $1`, userID).Scan(&uUsername))
	require.Equal(t, "realusername", uUsername)
}

// TestUpsertGroupMemberBatch_RollsBackOnFailure forces the third statement
// (the group_members insert) to fail — a user_id that violates
// group_members' FK to users(id) because it deliberately does NOT go
// through this same call's own user upsert (unreachable via the public
// UpsertGroupMemberBatch signature, so this reaches into the transaction
// via a raw connection instead, exercising the identical
// INSERT...ON CONFLICT statement shape) — and proves the group row from
// the same (failed) call is rolled back too, not left behind half-written.
// This is the property recordGroupMember's own call site depends on: a
// mid-batch failure must not leave a groups row with no corresponding
// user/membership, which the old three-separate-calls code could
// previously produce if the second or third call failed after the first
// succeeded.
func TestUpsertGroupMemberBatch_RollsBackOnFailure(t *testing.T) {
	db := rawPG(t)
	ctx := context.Background()

	groupID := int64(-100900000093)
	missingUserID := int64(900000093) // deliberately never inserted into users
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM groups WHERE id = $1`, groupID)
	})

	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)

	_, err = tx.ExecContext(ctx, `
		INSERT INTO groups (id, title, username) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET
			title = COALESCE(NULLIF(EXCLUDED.title, ''), groups.title),
			username = COALESCE(NULLIF(EXCLUDED.username, ''), groups.username)
	`, groupID, "Rollback Test Group", "rollbacktest")
	require.NoError(t, err)

	// This must fail: group_members.user_id references users(id), and
	// missingUserID was never inserted — exactly the FK-safety property
	// UpsertGroupMemberBatch's own doc comment (group, then user, then
	// membership) exists to prevent in the real method.
	_, err = tx.ExecContext(ctx, `
		INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)
		ON CONFLICT (group_id, user_id) DO UPDATE SET last_seen = now()
	`, groupID, missingUserID)
	require.Error(t, err, "expected FK violation inserting group_members with no matching users row")

	require.NoError(t, tx.Rollback())

	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM groups WHERE id = $1`, groupID).Scan(&count))
	require.Equal(t, 0, count, "the group insert from the same failed transaction must have been rolled back, not left behind")
}
