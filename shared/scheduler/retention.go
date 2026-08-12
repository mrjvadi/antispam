package scheduler

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// taskTypeRetention is the scheduler's own housekeeping task — it reuses
// the exact same durable-task mechanism it provides to every other caller
// (plan 018 §Phase C.4: "خودش یک task تکرارشونده", retention is itself a
// recurring task) rather than a separate goroutine/ticker.
const taskTypeRetention = "scheduler:retention"

// retentionDedupKey is fixed (not per-instance) so that even if multiple
// service replicas each call Run(), WithDedupKey keeps exactly one
// retention task pending at a time — a second Schedule call just becomes a
// no-op via the same collision path every other dedup'd caller gets.
const retentionDedupKey = "scheduler:retention:singleton"

// startRetention registers and self-schedules the periodic cleanup of
// terminal scheduled_tasks rows (plan 018 §Phase C.4) — called once from
// Run, so it only ever runs in the process(es) that actually execute
// tasks. Failure to schedule the first run is logged and swallowed: it's
// housekeeping, not correctness-critical, and Run must not fail to start
// over it.
func (s *Store) startRetention(ctx context.Context) {
	s.Register(taskTypeRetention, s.handleRetentionTask)
	if err := s.Schedule(ctx, taskTypeRetention, nil, time.Now().Add(s.retentionInterval), WithDedupKey(retentionDedupKey)); err != nil {
		s.log.Warn("scheduler: failed to schedule initial retention task", logger.Error(err))
	}
}

// handleRetentionTask deletes old terminal rows, then reschedules itself —
// the same dedup key means this never piles up even if Run is somehow
// invoked more than once.
func (s *Store) handleRetentionTask(ctx context.Context, _ []byte) error {
	n, err := s.pg.DeleteOldScheduledTasks(ctx, s.retentionDoneAfter, s.retentionDLQAfter)
	if err != nil {
		return err
	}
	if n > 0 {
		s.log.Info("scheduler: retention cleanup deleted old terminal rows", logger.Int64("deleted", n))
	}
	return s.Schedule(ctx, taskTypeRetention, nil, time.Now().Add(s.retentionInterval), WithDedupKey(retentionDedupKey))
}
