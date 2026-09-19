package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// TestDeleteOldScheduledTasks covers plan 018 §Phase C.4's retention
// policy: 'done' rows past doneAfter and 'dlq' rows past dlqAfter are
// removed; everything else (fresher terminal rows, and any non-terminal
// status regardless of age) is left alone.
func TestDeleteOldScheduledTasks(t *testing.T) {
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

	const taskType = "test:scheduler-retention"
	db := rawPG(t)
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM scheduled_tasks WHERE task_type = $1`, taskType)
	})

	insert := func(status string, updatedAt time.Time) int64 {
		var id int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO scheduled_tasks (task_type, payload, run_at, status, updated_at)
			VALUES ($1, '{}', NOW(), $2, $3)
			RETURNING id
		`, taskType, status, updatedAt).Scan(&id); err != nil {
			t.Fatalf("insert %s row: %v", status, err)
		}
		return id
	}

	oldDoneID := insert("done", time.Now().Add(-10*24*time.Hour))
	freshDoneID := insert("done", time.Now().Add(-1*time.Hour))
	oldDLQID := insert("dlq", time.Now().Add(-40*24*time.Hour))
	freshDLQID := insert("dlq", time.Now().Add(-1*24*time.Hour))
	oldPendingID := insert("pending", time.Now().Add(-40*24*time.Hour))

	if _, err := pg.DeleteOldScheduledTasks(ctx, 7*24*time.Hour, 30*24*time.Hour); err != nil {
		t.Fatalf("DeleteOldScheduledTasks: %v", err)
	}

	exists := func(id int64) bool {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM scheduled_tasks WHERE id = $1`, id).Scan(&count); err != nil {
			t.Fatalf("check existence of %d: %v", id, err)
		}
		return count == 1
	}

	if exists(oldDoneID) {
		t.Error("old done row should have been deleted")
	}
	if !exists(freshDoneID) {
		t.Error("fresh done row should NOT have been deleted")
	}
	if exists(oldDLQID) {
		t.Error("old dlq row should have been deleted")
	}
	if !exists(freshDLQID) {
		t.Error("fresh dlq row should NOT have been deleted")
	}
	if !exists(oldPendingID) {
		t.Error("old pending row should NOT have been deleted — retention only touches terminal statuses")
	}
}
