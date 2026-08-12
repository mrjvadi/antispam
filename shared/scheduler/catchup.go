package scheduler

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// StalePolicy decides what happens to a task type's tasks that get claimed
// long after they were due — the common case right after a downtime window
// (plan 018 §Phase C.4). Deliberately per-type, in code, not a DB column:
// the plan's own wording ("ستون stale_policy/stale_after_s per-type در
// registry کد، نه DB") — an operator reasoning about "is this unban still
// worth applying" is a code-level judgment call baked in by whoever wrote
// that task's handler, not a runtime-tunable setting.
type StalePolicy int

const (
	// FireLate runs the task regardless of how overdue it is — the
	// default (unregistered task types keep exactly today's behavior).
	// Correct for anything where the delayed side effect is still
	// meaningful even very late, e.g. an unban: better nine hours late
	// than never.
	FireLate StalePolicy = iota
	// SkipIfStale marks the task done without running its handler once
	// it's more than StaleAfter past due — for tasks whose relevance
	// expires, e.g. a periodic night-mode check that's now hours stale
	// and about to be superseded by the next one anyway.
	SkipIfStale
)

type catchUpEntry struct {
	policy     StalePolicy
	staleAfter time.Duration
}

// RegisterCatchUpPolicy opts a task type into SkipIfStale semantics. Call
// before Run; a task type never registered here keeps FireLate, the
// behavior every task type had before this sub-step existed.
func (s *Store) RegisterCatchUpPolicy(taskType string, policy StalePolicy, staleAfter time.Duration) {
	s.catchUp[taskType] = catchUpEntry{policy: policy, staleAfter: staleAfter}
}

// shouldSkipStale is the pure decision behind RegisterCatchUpPolicy — split
// out from runTask so the boundary condition (exactly staleAfter late) is
// unit-testable without a database.
func shouldSkipStale(entry catchUpEntry, dueAt, now time.Time) bool {
	if entry.policy != SkipIfStale {
		return false
	}
	return now.Sub(dueAt) > entry.staleAfter
}

// skipStaleTask marks a too-late SkipIfStale task done without ever
// calling its handler — a deliberate skip is a resolved outcome, not a
// failure, so it does not touch the retry/backoff/DLQ path at all.
func (s *Store) skipStaleTask(ctx context.Context, t pgstore.ScheduledTask) {
	tasksSkippedStale.WithLabelValues(t.TaskType).Inc()
	s.log.Warn("scheduler: task skipped, too stale to run (SkipIfStale policy)",
		logger.String("task_type", t.TaskType), logger.Int64("task_id", t.ID),
		logger.Any("due_at", t.DueAt))
	if err := s.pg.MarkTaskDone(ctx, t.ID); err != nil {
		s.log.Warn("scheduler: mark stale-skipped task done failed", logger.Error(err))
	}
}
