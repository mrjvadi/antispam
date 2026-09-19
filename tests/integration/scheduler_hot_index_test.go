package integration_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
)

// TestSchedHotIndex_EnqueueAndDequeueWindow covers plan 018 §Phase C.3's
// two Lua primitives directly: a task enqueued with a past next_run_at
// shows up in a due-window dequeue, is removed by that dequeue (so a
// second dequeue call doesn't see it again), and a task enqueued in the
// future does not show up until its score is due.
func TestSchedHotIndex_EnqueueAndDequeueWindow(t *testing.T) {
	store := redisstoreForIntegration(t)
	ctx := context.Background()

	dueID := time.Now().UnixNano()
	futureID := dueID + 1

	if err := store.SchedEnqueueDue(ctx, dueID, time.Now().Add(-time.Second)); err != nil {
		t.Fatalf("enqueue due: %v", err)
	}
	if err := store.SchedEnqueueDue(ctx, futureID, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("enqueue future: %v", err)
	}

	ids, err := store.SchedDequeueDueWindow(ctx, time.Now(), 100)
	if err != nil {
		t.Fatalf("dequeue window: %v", err)
	}
	var sawDue, sawFuture bool
	for _, id := range ids {
		if id == dueID {
			sawDue = true
		}
		if id == futureID {
			sawFuture = true
		}
	}
	if !sawDue {
		t.Errorf("dequeue window did not return the due task %d", dueID)
	}
	if sawFuture {
		t.Errorf("dequeue window returned the not-yet-due task %d", futureID)
	}

	// The due task was removed by the first dequeue — a second call must
	// not see it again.
	ids2, err := store.SchedDequeueDueWindow(ctx, time.Now(), 100)
	if err != nil {
		t.Fatalf("second dequeue window: %v", err)
	}
	for _, id := range ids2 {
		if id == dueID {
			t.Fatalf("due task %d was returned twice by dequeue window — should be removed on first read", dueID)
		}
	}

	t.Cleanup(func() {
		// Best-effort cleanup of the still-future entry (dequeue leaves it
		// indexed until its own due time).
		_, _ = store.SchedDequeueDueWindow(ctx, time.Now().Add(2*time.Hour), 1000)
	})
}

// TestScheduler_HotIndexWakesUpFasterThanPostgresPoll covers the actual
// wiring in shared/scheduler.Store: with EnableHotIndex on, a task
// scheduled to run "now" should be picked up well inside the 1s hot-poll
// interval, not only at the next 5s Postgres poll tick — proving the hot
// path is actually taken, not just present but dead code.
func TestScheduler_HotIndexWakesUpFasterThanPostgresPoll(t *testing.T) {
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
	rdb := redisstoreForIntegration(t)

	taskType := fmt.Sprintf("test:scheduler-hot-index-%d", time.Now().UnixNano())
	db := rawPG(t)
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM scheduled_tasks WHERE task_type = $1`, taskType)
	})

	sched := scheduler.New(pg, log)
	sched.EnableHotIndex(rdb)

	ran := make(chan struct{}, 1)
	sched.Register(taskType, func(ctx context.Context, payload []byte) error {
		select {
		case ran <- struct{}{}:
		default:
		}
		return nil
	})

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go sched.Run(runCtx)

	if err := sched.Schedule(ctx, taskType, map[string]string{}, time.Now()); err != nil {
		t.Fatalf("schedule: %v", err)
	}

	select {
	case <-ran:
		// Good — picked up via the hot loop, well inside the 5s Postgres
		// poll interval.
	case <-time.After(3 * time.Second):
		t.Fatal("task did not run within 3s — hot index does not appear to be waking the scheduler up faster than the 5s postgres poll")
	}
}
