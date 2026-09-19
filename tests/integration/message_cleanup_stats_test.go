package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// TestCleanupJobStats covers plan 015 Phase E item 2 (child plan 070) —
// pgstore.CleanupJobStats's planned/due/overdue bucketing. CleanupJobStats
// has no per-group filter (it's a fleet-wide shadow-planner health
// signal, matching how the gauges it backs are consumed), so this test
// can't assert exact counts against a shared database other tests or a
// live worker might also be writing to — it captures a baseline, inserts
// exactly one receipt+job into each bucket via the real
// pg.CreateMessageReceipt path (not a raw INSERT, so it also exercises
// the same paired-write CreateMessageReceipt itself uses), and asserts
// each bucket's count increased by exactly 1.
func TestCleanupJobStats(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	if err := pg.Ping(context.Background()); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}

	ctx := context.Background()
	now := time.Now()
	nonce := now.UnixNano()

	db := rawPG(t)
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM message_cleanup_jobs WHERE chat_id = $1`, -nonce)
		_, _ = db.ExecContext(ctx, `DELETE FROM telegram_message_receipts WHERE chat_id = $1`, -nonce)
	})

	before, err := pg.CleanupJobStats(ctx, now)
	if err != nil {
		t.Fatalf("baseline CleanupJobStats: %v", err)
	}

	var msgIDCounter int64
	seed := func(actionSuffix string, deleteDueAt time.Time, deadlineAfter time.Duration) {
		t.Helper()
		msgIDCounter++
		receipt := pgstore.TelegramMessageReceipt{
			ActionID:     "test:cleanup-stats:" + actionSuffix,
			ChatID:       -nonce,
			MessageID:    nonce + msgIDCounter, // unique per seed — telegram_message_receipts has a (chat_id, message_id) unique constraint
			SenderBotID:  1,
			Surface:      "warn",
			SentAt:       now,
			LifetimeMode: "fixed_duration",
			DeleteDueAt:  &deleteDueAt,
		}
		if _, _, err := pg.CreateMessageReceipt(ctx, receipt, deadlineAfter); err != nil {
			t.Fatalf("seed %s: CreateMessageReceipt: %v", actionSuffix, err)
		}
	}

	// Planned: due an hour from now, nowhere near its deadline.
	seed("planned", now.Add(time.Hour), 24*time.Hour)
	// Due: already past due_at, deadline still an hour out.
	seed("due", now.Add(-time.Minute), time.Hour+time.Minute)
	// Overdue: both due_at and deadline_at already in the past.
	seed("overdue", now.Add(-48*time.Hour), time.Minute)

	after, err := pg.CleanupJobStats(ctx, now)
	if err != nil {
		t.Fatalf("CleanupJobStats after seeding: %v", err)
	}

	if got, want := after.Planned-before.Planned, int64(1); got != want {
		t.Errorf("Planned delta = %d, want %d", got, want)
	}
	if got, want := after.Due-before.Due, int64(1); got != want {
		t.Errorf("Due delta = %d, want %d", got, want)
	}
	if got, want := after.Overdue-before.Overdue, int64(1); got != want {
		t.Errorf("Overdue delta = %d, want %d", got, want)
	}
}
