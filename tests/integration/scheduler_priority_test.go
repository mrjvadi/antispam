package integration_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
)

// TestClaimDueTasks_PriorityOrdering covers plan 018 §Phase C.2's claim
// order: critical before normal before low, regardless of insertion order
// or run_at spacing within that same due batch.
func TestClaimDueTasks_PriorityOrdering(t *testing.T) {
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

	const taskType = "test:scheduler-priority-ordering"
	db := rawPG(t)
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM scheduled_tasks WHERE task_type = $1`, taskType)
	})

	now := time.Now()
	// Inserted low, normal, critical (deliberately not priority order) —
	// low is due earliest, critical due latest, to prove priority wins
	// over run_at, not just insertion order.
	lowID, err := pg.InsertScheduledTask(ctx, taskType, []byte(`{}`), now.Add(-3*time.Second), int16(scheduler.PriorityLow), nil)
	if err != nil {
		t.Fatalf("insert low: %v", err)
	}
	normalID, err := pg.InsertScheduledTask(ctx, taskType, []byte(`{}`), now.Add(-2*time.Second), int16(scheduler.PriorityNormal), nil)
	if err != nil {
		t.Fatalf("insert normal: %v", err)
	}
	criticalID, err := pg.InsertScheduledTask(ctx, taskType, []byte(`{}`), now.Add(-1*time.Second), int16(scheduler.PriorityCritical), nil)
	if err != nil {
		t.Fatalf("insert critical: %v", err)
	}

	claimed, err := pg.ClaimDueTasks(ctx, 10, time.Minute)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	var ourOrder []int64
	for _, task := range claimed {
		if task.ID == lowID || task.ID == normalID || task.ID == criticalID {
			ourOrder = append(ourOrder, task.ID)
		}
	}
	if len(ourOrder) != 3 {
		t.Fatalf("expected to claim all 3 test tasks, got %d: %v", len(ourOrder), ourOrder)
	}
	if ourOrder[0] != criticalID || ourOrder[1] != normalID || ourOrder[2] != lowID {
		t.Fatalf("claim order = %v, want [critical=%d, normal=%d, low=%d]", ourOrder, criticalID, normalID, lowID)
	}
}

// TestInsertScheduledTask_DedupKeySkipsDuplicate covers plan 018 §Phase
// C.2's dedup contract: a second Schedule call with the same dedup_key
// while the first is still pending must not create a second row.
func TestInsertScheduledTask_DedupKeySkipsDuplicate(t *testing.T) {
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

	const taskType = "test:scheduler-dedup"
	dedupKey := "test:scheduler-dedup:unique-key-1"
	db := rawPG(t)
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM scheduled_tasks WHERE task_type = $1`, taskType)
	})

	runAt := time.Now().Add(time.Minute)
	firstID, err := pg.InsertScheduledTask(ctx, taskType, []byte(`{}`), runAt, int16(scheduler.PriorityNormal), &dedupKey)
	if err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if firstID == 0 {
		t.Fatal("first insert with a fresh dedup_key should return a real id, got 0")
	}

	secondID, err := pg.InsertScheduledTask(ctx, taskType, []byte(`{}`), runAt, int16(scheduler.PriorityNormal), &dedupKey)
	if err != nil {
		t.Fatalf("second insert: %v", err)
	}
	if secondID != 0 {
		t.Fatalf("second insert with a colliding dedup_key should be skipped (id=0), got id=%d", secondID)
	}

	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM scheduled_tasks WHERE task_type = $1`, taskType).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected exactly 1 row after a dedup'd insert, got %d", count)
	}
}

// TestScheduler_ConcurrentPoolRunsTasksInParallel covers plan 018 §Phase
// C.2's replacement of the old one-poll-tick-at-a-time serial loop: several
// due tasks handed to Run() in the same poll should execute overlapping in
// time, bounded by the pool's configured limit — not strictly one after
// another.
func TestScheduler_ConcurrentPoolRunsTasksInParallel(t *testing.T) {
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

	const taskType = "test:scheduler-concurrent-pool"
	db := rawPG(t)
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM scheduled_tasks WHERE task_type = $1`, taskType)
	})

	sched := scheduler.New(pg, log)

	var inFlight, maxObserved int64
	done := make(chan struct{}, 10)
	sched.Register(taskType, func(ctx context.Context, payload []byte) error {
		cur := atomic.AddInt64(&inFlight, 1)
		for {
			max := atomic.LoadInt64(&maxObserved)
			if cur <= max || atomic.CompareAndSwapInt64(&maxObserved, max, cur) {
				break
			}
		}
		time.Sleep(200 * time.Millisecond)
		atomic.AddInt64(&inFlight, -1)
		done <- struct{}{}
		return nil
	})

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go sched.Run(runCtx)

	now := time.Now().Add(-time.Second)
	const n = 10
	for i := range n {
		if _, err := pg.InsertScheduledTask(ctx, taskType, []byte(`{}`), now, int16(scheduler.PriorityNormal), nil); err != nil {
			t.Fatalf("insert task %d: %v", i, err)
		}
	}

	timeout := time.After(15 * time.Second)
	for range n {
		select {
		case <-done:
		case <-timeout:
			t.Fatal("timed out waiting for all tasks to run")
		}
	}

	if atomic.LoadInt64(&maxObserved) < 2 {
		t.Fatalf("expected at least 2 tasks to run concurrently at some point, max observed = %d", maxObserved)
	}
}
