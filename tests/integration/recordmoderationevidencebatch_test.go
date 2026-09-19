package integration_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// recordmoderationevidencebatch_test.go covers Lever 2 batching's Bucket C
// item 2: pgstore.RecordModerationEvidenceBatch, the cross-message batching
// counterpart to RecordModerationEvidence (services/command-handler/
// cmdhandler/moderationevidencebatch.go's own consumer). Same real-or-skip
// Postgres convention as upsertgroupmemberbatchmulti_test.go, same package.

func TestRecordModerationEvidenceBatch_AllSucceedLandEveryRow(t *testing.T) {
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
	groupID := base
	evidences := make([]pgstore.ModerationEvidence, 0, 5)
	for i := 0; i < 5; i++ {
		evidences = append(evidences, pgstore.ModerationEvidence{
			GroupID:   groupID,
			UserID:    base + int64(i) + 1,
			AdminID:   base + 9000,
			Action:    "ban",
			BotMissed: true,
			Features:  json.RawMessage(`[{"d":["spam.example"]}]`),
		})
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM moderation_evidence WHERE group_id = $1`, groupID)
	})

	succeeded, err := pg.RecordModerationEvidenceBatch(ctx, evidences)
	require.NoError(t, err)
	require.Len(t, succeeded, len(evidences))
	for i, ok := range succeeded {
		require.Truef(t, ok, "evidence %d expected to succeed", i)
	}

	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM moderation_evidence WHERE group_id = $1`, groupID).Scan(&count))
	require.Equal(t, len(evidences), count, "every evidence row should have landed")
}

// TestRecordModerationEvidenceBatch_OneBadRowRollsBackOnlyItself manufactures
// a genuine per-row failure (not a synthetic one): moderation_evidence.features
// is a real jsonb column, so a document containing malformed JSON is a
// genuine, server-rejected write — Postgres itself refuses "invalid input
// syntax for type json" — exercising the exact SAVEPOINT/ROLLBACK TO
// SAVEPOINT path this method exists for, exactly like
// upsertgroupmemberbatchmulti_test.go's own real lock-timeout failure.
func TestRecordModerationEvidenceBatch_OneBadRowRollsBackOnlyItself(t *testing.T) {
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
	groupID := base

	evidences := []pgstore.ModerationEvidence{
		{GroupID: groupID, UserID: base + 1, AdminID: base + 9000, Action: "ban", Features: json.RawMessage(`[{"d":["good1.example"]}]`)},
		{GroupID: groupID, UserID: base + 2, AdminID: base + 9000, Action: "ban", Features: json.RawMessage(`not valid json`)}, // malformed — real jsonb rejection
		{GroupID: groupID, UserID: base + 3, AdminID: base + 9000, Action: "ban", Features: json.RawMessage(`[{"d":["good2.example"]}]`)},
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM moderation_evidence WHERE group_id = $1`, groupID)
	})

	succeeded, err := pg.RecordModerationEvidenceBatch(ctx, evidences)
	require.NoError(t, err, "the whole-batch call itself must succeed even though one row inside it fails")
	require.Len(t, succeeded, 3)
	require.True(t, succeeded[0], "good row 1 must have committed")
	require.False(t, succeeded[1], "malformed-json row must have been rolled back to its savepoint")
	require.True(t, succeeded[2], "good row 2 must have committed despite row 1's failure")

	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM moderation_evidence WHERE group_id = $1`, groupID).Scan(&count))
	require.Equal(t, 2, count, "only the two good rows should have landed")

	var badCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM moderation_evidence WHERE group_id = $1 AND user_id = $2`, groupID, base+2).Scan(&badCount))
	require.Equal(t, 0, badCount, "the malformed row must never have landed")
}

func TestRecordModerationEvidenceBatch_EmptyInputIsNoop(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	if err := pg.Ping(context.Background()); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}

	succeeded, err := pg.RecordModerationEvidenceBatch(context.Background(), nil)
	require.NoError(t, err)
	require.Nil(t, succeeded)
}
