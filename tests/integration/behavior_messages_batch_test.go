package integration_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// TestRecordBehaviorMessagesBatch covers the batch write path
// behavior-analyzer's message_seen handling was rewritten onto (found
// 2026-08-17 via a load test: the old per-message RecordBehaviorMessage
// cost up to 6 sequential Postgres round trips per message and was by a
// wide margin the slowest consumer in the pipeline under sustained load).
// Verifies the batch produces the exact same aggregate state N calls to
// RecordBehaviorMessage would have, against a real Postgres instance —
// not just that the SQL compiles.
func TestRecordBehaviorMessagesBatch(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	ctx := context.Background()
	if err := pg.Ping(ctx); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}

	db := rawPG(t)
	userA := -(int64(1) << 40) - 22001
	userB := -(int64(1) << 40) - 22002
	groupX := -(int64(1) << 40) - 22101
	groupY := -(int64(1) << 40) - 22102
	t.Cleanup(func() {
		for _, u := range []int64{userA, userB} {
			_, _ = db.ExecContext(ctx, `DELETE FROM behavior_daily WHERE user_id = $1`, u)
			_, _ = db.ExecContext(ctx, `DELETE FROM user_group_behavior WHERE user_id = $1`, u)
			_, _ = db.ExecContext(ctx, `DELETE FROM user_behavior_profiles WHERE user_id = $1`, u)
		}
	})

	// userA: 3 messages in groupX, 2 in groupY (global total 5).
	// userB: 1 message in groupX, and 4 with no group context at all
	// (global total 5, but only 1 group-scoped message).
	entries := []pgstore.BehaviorMessageEntry{
		{UserID: userA, GroupID: groupX, Count: 3},
		{UserID: userA, GroupID: groupY, Count: 2},
		{UserID: userB, GroupID: groupX, Count: 1},
		{UserID: userB, GroupID: 0, Count: 4},
	}
	if err := pg.RecordBehaviorMessagesBatch(ctx, entries); err != nil {
		t.Fatalf("RecordBehaviorMessagesBatch: %v", err)
	}

	var totalA, totalB int64
	if err := db.QueryRowContext(ctx, `SELECT total_messages FROM user_behavior_profiles WHERE user_id = $1`, userA).Scan(&totalA); err != nil {
		t.Fatalf("query total_messages userA: %v", err)
	}
	if totalA != 5 {
		t.Errorf("userA total_messages = %d, want 5", totalA)
	}
	if err := db.QueryRowContext(ctx, `SELECT total_messages FROM user_behavior_profiles WHERE user_id = $1`, userB).Scan(&totalB); err != nil {
		t.Fatalf("query total_messages userB: %v", err)
	}
	if totalB != 5 {
		t.Errorf("userB total_messages = %d, want 5", totalB)
	}

	var countAX, countAY, countBX int64
	if err := db.QueryRowContext(ctx, `SELECT message_count FROM user_group_behavior WHERE user_id = $1 AND group_id = $2`, userA, groupX).Scan(&countAX); err != nil {
		t.Fatalf("query userA/groupX: %v", err)
	}
	if countAX != 3 {
		t.Errorf("userA/groupX message_count = %d, want 3", countAX)
	}
	if err := db.QueryRowContext(ctx, `SELECT message_count FROM user_group_behavior WHERE user_id = $1 AND group_id = $2`, userA, groupY).Scan(&countAY); err != nil {
		t.Fatalf("query userA/groupY: %v", err)
	}
	if countAY != 2 {
		t.Errorf("userA/groupY message_count = %d, want 2", countAY)
	}
	if err := db.QueryRowContext(ctx, `SELECT message_count FROM user_group_behavior WHERE user_id = $1 AND group_id = $2`, userB, groupX).Scan(&countBX); err != nil {
		t.Fatalf("query userB/groupX: %v", err)
	}
	if countBX != 1 {
		t.Errorf("userB/groupX message_count = %d, want 1", countBX)
	}

	// A second batch must accumulate on top of the first, matching
	// RecordBehaviorMessage's own ON CONFLICT ... + N semantics exactly.
	if err := pg.RecordBehaviorMessagesBatch(ctx, []pgstore.BehaviorMessageEntry{
		{UserID: userA, GroupID: groupX, Count: 7},
	}); err != nil {
		t.Fatalf("second RecordBehaviorMessagesBatch: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT total_messages FROM user_behavior_profiles WHERE user_id = $1`, userA).Scan(&totalA); err != nil {
		t.Fatalf("query total_messages userA after 2nd batch: %v", err)
	}
	if totalA != 12 {
		t.Errorf("userA total_messages after 2nd batch = %d, want 12 (5 + 7)", totalA)
	}
	if err := db.QueryRowContext(ctx, `SELECT message_count FROM user_group_behavior WHERE user_id = $1 AND group_id = $2`, userA, groupX).Scan(&countAX); err != nil {
		t.Fatalf("query userA/groupX after 2nd batch: %v", err)
	}
	if countAX != 10 {
		t.Errorf("userA/groupX message_count after 2nd batch = %d, want 10 (3 + 7)", countAX)
	}
}

// TestRecordBehaviorMessagesBatch_Empty guards the trivial but real
// no-op case — the caller (behavior-analyzer's flushSeen) can call this
// with an empty slice whenever a flush tick fires with nothing buffered.
func TestRecordBehaviorMessagesBatch_Empty(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	ctx := context.Background()
	if err := pg.Ping(ctx); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}
	if err := pg.RecordBehaviorMessagesBatch(ctx, nil); err != nil {
		t.Errorf("RecordBehaviorMessagesBatch(nil) = %v, want nil", err)
	}
}
