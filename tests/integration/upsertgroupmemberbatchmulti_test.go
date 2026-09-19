package integration_test

import (
	"context"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// upsertgroupmemberbatchmulti_test.go covers plan 091 phase 3 item 4:
// pgstore.UpsertGroupMemberBatchMulti, the cross-message batching
// counterpart to UpsertGroupMemberBatch (upsertgroupmemberbatch_test.go,
// same package, same real-or-skip Postgres convention). These tests prove
// the property the batch consumer (services/dispatcher/dispatcher/
// groupmemberbatch.go) actually depends on: all-succeed lands every row in
// one transaction, and — the whole point of the per-row SAVEPOINT design —
// one bad row rolls back only that row while every other row in the same
// call still commits, verified by checking exactly which rows exist
// afterward.

func TestUpsertGroupMemberBatchMulti_AllSucceedLandEveryRow(t *testing.T) {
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

	base := time.Now().UnixNano()
	sightings := make([]pgstore.GroupMemberSighting, 0, 5)
	for i := 0; i < 5; i++ {
		groupID := -(base + int64(i))
		userID := base + int64(i) + 1
		sightings = append(sightings, pgstore.GroupMemberSighting{
			GroupID:       groupID,
			GroupTitle:    "Multi Batch Group",
			GroupUsername: "multibatchgroup",
			UserID:        userID,
			Username:      "multibatchuser",
			FirstName:     "Multi",
			LastName:      "Batch",
		})
	}
	t.Cleanup(func() {
		for _, s := range sightings {
			_, _ = db.ExecContext(ctx, `DELETE FROM group_members WHERE group_id = $1 AND user_id = $2`, s.GroupID, s.UserID)
			_, _ = db.ExecContext(ctx, `DELETE FROM groups WHERE id = $1`, s.GroupID)
			_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, s.UserID)
		}
	})

	succeeded, err := pg.UpsertGroupMemberBatchMulti(ctx, sightings)
	require.NoError(t, err)
	require.Len(t, succeeded, len(sightings))
	for i, ok := range succeeded {
		require.Truef(t, ok, "sighting %d expected to succeed", i)
	}

	for _, s := range sightings {
		var groupCount, userCount, memberCount int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM groups WHERE id = $1`, s.GroupID).Scan(&groupCount))
		require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE id = $1`, s.UserID).Scan(&userCount))
		require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_members WHERE group_id = $1 AND user_id = $2`, s.GroupID, s.UserID).Scan(&memberCount))
		require.Equal(t, 1, groupCount, "group %d should have landed", s.GroupID)
		require.Equal(t, 1, userCount, "user %d should have landed", s.UserID)
		require.Equal(t, 1, memberCount, "membership (%d,%d) should have landed", s.GroupID, s.UserID)
	}
}

// TestUpsertGroupMemberBatchMulti_OneBadRowRollsBackOnlyItself is the core
// property this method exists for: a batch of N independent sightings must
// not be all-or-nothing. To make one row genuinely fail through the public
// API (the schema has no column-level constraint any valid
// GroupMemberSighting could violate — group/user upserts always succeed,
// and by construction the membership insert always follows its own row's
// group+user inserts in the same transaction, so it can never hit an FK
// violation the way upsertgroupmemberbatch_test.go's raw-connection test
// manufactures one for the single-sighting method), this holds a
// row-level lock on the "bad" row's own groups row open from a second,
// concurrent connection for longer than pgstore.GroupMemberBatchLockTimeout
// (shortened here so the test does not have to wait out the 3s
// production default) — a real, reproducible lock-timeout failure, not a
// synthetic one, exercising the exact code path
// UpsertGroupMemberBatchMulti's own SET LOCAL lock_timeout guards against.
func TestUpsertGroupMemberBatchMulti_OneBadRowRollsBackOnlyItself(t *testing.T) {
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

	base := time.Now().UnixNano()
	goodGroupID, goodUserID := -(base + 1000), base+1001
	badGroupID, badUserID := -(base + 2000), base+2001

	// The "bad" row's group must already exist before we can hold a lock
	// on its row — a lock on a not-yet-inserted row is meaningless. Insert
	// it directly (not via the method under test) so its own first
	// statement inside the batch call becomes an UPDATE-via-ON-CONFLICT
	// against an existing, lockable row rather than a fresh INSERT.
	_, err = db.ExecContext(ctx, `INSERT INTO groups (id, title, username) VALUES ($1, $2, $3)`, badGroupID, "Pre-existing", "preexisting")
	require.NoError(t, err)

	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM group_members WHERE (group_id = $1 AND user_id = $2) OR (group_id = $3 AND user_id = $4)`, goodGroupID, goodUserID, badGroupID, badUserID)
		_, _ = db.ExecContext(ctx, `DELETE FROM groups WHERE id IN ($1, $2)`, goodGroupID, badGroupID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id IN ($1, $2)`, goodUserID, badUserID)
	})

	// Shorten the lock timeout for this test only, restored afterward —
	// GroupMemberBatchLockTimeout is a package-level var precisely so a
	// test can do this (see its own doc comment in store.go).
	original := pgstore.GroupMemberBatchLockTimeout
	pgstore.GroupMemberBatchLockTimeout = 300 * time.Millisecond
	t.Cleanup(func() { pgstore.GroupMemberBatchLockTimeout = original })

	// Hold a row lock on the bad group's row from a second connection
	// (db's own pool, separate from pg's own pgstore.New pool) for the
	// duration of the batch call below — *sql.Tx pins one dedicated
	// connection for its lifetime, so this genuinely blocks pg's own
	// UPDATE-via-ON-CONFLICT attempt on the same row until either the lock
	// releases or pg's own SET LOCAL lock_timeout (shortened above) gives
	// up on it. Rollback is safe to call twice (returns sql.ErrTxDone the
	// second time, not a panic), so both the explicit call below and the
	// deferred Cleanup are safe.
	lockTx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lockTx.Rollback() })
	_, err = lockTx.ExecContext(ctx, `SELECT * FROM groups WHERE id = $1 FOR UPDATE`, badGroupID)
	require.NoError(t, err)

	sightings := []pgstore.GroupMemberSighting{
		{GroupID: goodGroupID, GroupTitle: "Good Group", Username: "gooduser", UserID: goodUserID, FirstName: "Good"},
		{GroupID: badGroupID, GroupTitle: "Should Not Land", UserID: badUserID, FirstName: "Bad"},
	}

	succeeded, err := pg.UpsertGroupMemberBatchMulti(ctx, sightings)
	require.NoError(t, err, "the whole-batch call itself must succeed even though one row inside it fails")
	require.Len(t, succeeded, 2)
	require.True(t, succeeded[0], "the good row must have committed")
	require.False(t, succeeded[1], "the lock-contended row must have been rolled back to its savepoint")

	// Release the lock now that the batch call is done — the DB-level
	// checks below need it released (they read the same row).
	require.NoError(t, lockTx.Rollback())

	var goodGroupCount, goodMemberCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM groups WHERE id = $1`, goodGroupID).Scan(&goodGroupCount))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_members WHERE group_id = $1 AND user_id = $2`, goodGroupID, goodUserID).Scan(&goodMemberCount))
	require.Equal(t, 1, goodGroupCount, "good row's group must have landed")
	require.Equal(t, 1, goodMemberCount, "good row's membership must have landed")

	var badUserCount, badMemberCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE id = $1`, badUserID).Scan(&badUserCount))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_members WHERE group_id = $1 AND user_id = $2`, badGroupID, badUserID).Scan(&badMemberCount))
	require.Equal(t, 0, badUserCount, "bad row's user insert must have been rolled back (never reached — the group statement failed first)")
	require.Equal(t, 0, badMemberCount, "bad row's membership must never have landed")

	// The bad row's group itself was pre-existing (inserted directly above,
	// outside the failed savepoint) — it must still exist, untouched by the
	// rolled-back UPDATE, proving the rollback undid only this batch call's
	// own attempted change, not the pre-existing row itself.
	var badGroupTitle string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT title FROM groups WHERE id = $1`, badGroupID).Scan(&badGroupTitle))
	require.Equal(t, "Pre-existing", badGroupTitle, "the bad row's attempted title update must have rolled back")
}

// TestUpsertGroupMemberBatchMulti_BulkFastPathDeduplicatesWithinBatch covers
// the optimistic bulk multi-row INSERT fast path added to fix
// dispatcher-groupmember-batch's own throughput lag (see store.go's own
// doc comment on UpsertGroupMemberBatchMulti for the full reasoning): a
// batch collected across many messages from the same busy group very
// plausibly contains multiple sightings sharing a group_id, a user_id, or
// a full (group_id, user_id) pair, which Postgres's multi-row
// "ON CONFLICT DO UPDATE" rejects outright if sent undeduplicated ("command
// cannot affect row a second time"). This test builds a batch with all
// three kinds of duplication in one call and verifies both that every
// sighting is reported as succeeded (the bulk path acks the whole batch)
// and that the values actually landed follow the documented policy:
// last-sighting-in-arrival-order wins per key, independently for each of
// the three target tables' own dedup key (group id / user id /
// (group id, user id) pair).
func TestUpsertGroupMemberBatchMulti_BulkFastPathDeduplicatesWithinBatch(t *testing.T) {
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

	base := time.Now().UnixNano()
	g1, g2 := -(base + 3000), -(base + 3001)
	u1, u2 := base+3002, base+3003

	sightings := []pgstore.GroupMemberSighting{
		// S1: first sighting of g1 and u1 — a (g1,u1) pair.
		{GroupID: g1, GroupTitle: "G1 v1", GroupUsername: "g1v1", UserID: u1, Username: "u1v1", FirstName: "U1First-v1", LastName: "U1Last-v1"},
		// S2: same group g1 AND same pair (g1,u1) AND same user u1 as S1 —
		// duplicates all three keys at once.
		{GroupID: g1, GroupTitle: "G1 v2", GroupUsername: "g1v2", UserID: u1, Username: "u1v2", FirstName: "U1First-v2", LastName: "U1Last-v2"},
		// S3: new group g2, same user u1 again (third occurrence) — new
		// pair (g2,u1), duplicate user key only.
		{GroupID: g2, GroupTitle: "G2 only", GroupUsername: "g2only", UserID: u1, Username: "u1v3", FirstName: "U1First-v3", LastName: "U1Last-v3"},
		// S4: group g1 again (third occurrence), new user u2 — new pair
		// (g1,u2), duplicate group key only.
		{GroupID: g1, GroupTitle: "G1 v3 final", GroupUsername: "g1v3", UserID: u2, Username: "u2v1", FirstName: "U2First", LastName: "U2Last"},
	}

	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM group_members WHERE (group_id = $1 AND user_id = $2) OR (group_id = $3 AND user_id = $2) OR (group_id = $1 AND user_id = $4)`, g1, u1, g2, u2)
		_, _ = db.ExecContext(ctx, `DELETE FROM groups WHERE id IN ($1, $2)`, g1, g2)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id IN ($1, $2)`, u1, u2)
	})

	succeeded, err := pg.UpsertGroupMemberBatchMulti(ctx, sightings)
	require.NoError(t, err)
	require.Len(t, succeeded, len(sightings))
	for i, ok := range succeeded {
		require.Truef(t, ok, "sighting %d expected to succeed via the bulk fast path", i)
	}

	// groups: g1's last occurrence is S4, g2's only/last occurrence is S3.
	var g1Title, g1Username string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT title, username FROM groups WHERE id = $1`, g1).Scan(&g1Title, &g1Username))
	require.Equal(t, "G1 v3 final", g1Title, "group g1's title should reflect its LAST sighting in the batch (S4), not S1/S2")
	require.Equal(t, "g1v3", g1Username)

	var g2Title, g2Username string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT title, username FROM groups WHERE id = $1`, g2).Scan(&g2Title, &g2Username))
	require.Equal(t, "G2 only", g2Title)
	require.Equal(t, "g2only", g2Username)

	// users: u1's last occurrence across the whole batch is S3 (S1, S2, S3
	// all name u1 — S3 is last), u2's only occurrence is S4.
	var u1Username, u1First, u1Last string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT username, first_name, last_name FROM users WHERE id = $1`, u1).Scan(&u1Username, &u1First, &u1Last))
	require.Equal(t, "u1v3", u1Username, "user u1's fields should reflect its LAST sighting in the batch (S3), not S1/S2")
	require.Equal(t, "U1First-v3", u1First)
	require.Equal(t, "U1Last-v3", u1Last)

	var u2Username string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT username FROM users WHERE id = $1`, u2).Scan(&u2Username))
	require.Equal(t, "u2v1", u2Username)

	// group_members: (g1,u1) from S1+S2 collapses to exactly one row;
	// (g2,u1) from S3 and (g1,u2) from S4 are each their own row — three
	// distinct membership rows total from four sightings.
	var pairCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_members WHERE (group_id = $1 AND user_id = $2) OR (group_id = $3 AND user_id = $2) OR (group_id = $1 AND user_id = $4)`, g1, u1, g2, u2).Scan(&pairCount))
	require.Equal(t, 3, pairCount, "duplicate (g1,u1) pair from S1/S2 must collapse to one row, not two")
}

// TestUpsertGroupMemberBatchMulti_BulkFailureFallsBackAndIsolatesBadRow is
// the critical regression guard for the fallback design: when the bulk
// multi-row fast path fails for any reason, the whole bulk attempt must
// roll back and the batch must be reprocessed via the per-row SAVEPOINT
// fallback — NOT nak/drop the entire batch, including its otherwise-good
// rows. This forces a real bulk failure the same way
// TestUpsertGroupMemberBatchMulti_OneBadRowRollsBackOnlyItself does (a row
// lock held open past pgstore.GroupMemberBatchLockTimeout — bulk's
// multi-row groups INSERT contends on that same lock and its ON CONFLICT
// DO UPDATE branch blocks then times out, failing the whole bulk
// statement/transaction), but with three good rows around the one bad row
// (not just one) to make it a stronger guard against "the fallback
// silently drops the rest of the batch".
func TestUpsertGroupMemberBatchMulti_BulkFailureFallsBackAndIsolatesBadRow(t *testing.T) {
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

	base := time.Now().UnixNano()
	good1G, good1U := -(base + 4000), base+4001
	good2G, good2U := -(base + 4010), base+4011
	good3G, good3U := -(base + 4020), base+4021
	badG, badU := -(base + 4030), base+4031

	// The "bad" row's group must pre-exist so there is a row to lock.
	_, err = db.ExecContext(ctx, `INSERT INTO groups (id, title, username) VALUES ($1, $2, $3)`, badG, "Pre-existing", "preexisting")
	require.NoError(t, err)

	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM group_members WHERE (group_id = $1 AND user_id = $2) OR (group_id = $3 AND user_id = $4) OR (group_id = $5 AND user_id = $6) OR (group_id = $7 AND user_id = $8)`,
			good1G, good1U, good2G, good2U, good3G, good3U, badG, badU)
		_, _ = db.ExecContext(ctx, `DELETE FROM groups WHERE id IN ($1, $2, $3, $4)`, good1G, good2G, good3G, badG)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id IN ($1, $2, $3, $4)`, good1U, good2U, good3U, badU)
	})

	original := pgstore.GroupMemberBatchLockTimeout
	pgstore.GroupMemberBatchLockTimeout = 300 * time.Millisecond
	t.Cleanup(func() { pgstore.GroupMemberBatchLockTimeout = original })

	lockTx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lockTx.Rollback() })
	_, err = lockTx.ExecContext(ctx, `SELECT * FROM groups WHERE id = $1 FOR UPDATE`, badG)
	require.NoError(t, err)

	// Bad row placed in the middle of the batch, not first or last, so a
	// bug that only isolates edge positions wouldn't be masked.
	sightings := []pgstore.GroupMemberSighting{
		{GroupID: good1G, GroupTitle: "Good One", UserID: good1U, FirstName: "GoodOne"},
		{GroupID: good2G, GroupTitle: "Good Two", UserID: good2U, FirstName: "GoodTwo"},
		{GroupID: badG, GroupTitle: "Should Not Land", UserID: badU, FirstName: "Bad"},
		{GroupID: good3G, GroupTitle: "Good Three", UserID: good3U, FirstName: "GoodThree"},
	}

	succeeded, err := pg.UpsertGroupMemberBatchMulti(ctx, sightings)
	require.NoError(t, err, "the whole-batch call must succeed even though its bulk fast path fails internally and falls back")
	require.Len(t, succeeded, 4)
	require.True(t, succeeded[0], "good row 1 must have committed via the per-row fallback")
	require.True(t, succeeded[1], "good row 2 must have committed via the per-row fallback")
	require.False(t, succeeded[2], "the lock-contended bad row must have been rolled back to its own savepoint")
	require.True(t, succeeded[3], "good row 3 must have committed via the per-row fallback — the fallback must not silently drop rows after the bad one")

	require.NoError(t, lockTx.Rollback())

	for _, g := range []struct {
		groupID, userID int64
		label           string
	}{
		{good1G, good1U, "good1"},
		{good2G, good2U, "good2"},
		{good3G, good3U, "good3"},
	} {
		var groupCount, memberCount int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM groups WHERE id = $1`, g.groupID).Scan(&groupCount))
		require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_members WHERE group_id = $1 AND user_id = $2`, g.groupID, g.userID).Scan(&memberCount))
		require.Equalf(t, 1, groupCount, "%s's group must have landed despite the bad row in the same batch", g.label)
		require.Equalf(t, 1, memberCount, "%s's membership must have landed despite the bad row in the same batch", g.label)
	}

	var badUserCount, badMemberCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE id = $1`, badU).Scan(&badUserCount))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_members WHERE group_id = $1 AND user_id = $2`, badG, badU).Scan(&badMemberCount))
	require.Equal(t, 0, badUserCount, "bad row's user insert must never have landed")
	require.Equal(t, 0, badMemberCount, "bad row's membership must never have landed")

	var badGroupTitle string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT title FROM groups WHERE id = $1`, badG).Scan(&badGroupTitle))
	require.Equal(t, "Pre-existing", badGroupTitle, "the bad row's attempted title update must have rolled back, both in the failed bulk attempt and its per-row fallback")
}

// TestUpsertGroupMemberBatchMulti_EmptyInputIsNoop guards the len==0 early
// return — the batch consumer's own processGroupMemberBatch never calls
// this with zero sightings today, but a nil/empty slice must stay cheap
// and safe rather than opening a transaction for nothing.
func TestUpsertGroupMemberBatchMulti_EmptyInputIsNoop(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	if err := pg.Ping(context.Background()); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}

	succeeded, err := pg.UpsertGroupMemberBatchMulti(context.Background(), nil)
	require.NoError(t, err)
	require.Nil(t, succeeded)
}
