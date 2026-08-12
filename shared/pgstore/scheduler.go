package pgstore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"
)

// ScheduledTask is a durable delayed operation (prog.md §22) — replaces
// unmanaged in-process `go func(){ time.Sleep(...) }()` timers so a service
// restart doesn't lose a pending auto-delete/auto-reopen/etc.
type ScheduledTask struct {
	ID       int64
	TaskType string
	Payload  []byte // JSON
	Attempts int
	// Priority orders claims (plan 018 §Phase C.2, ORDER BY priority,
	// run_at) — lower value claims first. Mirrors shared/scheduler's own
	// Priority constants (0=critical, 1=normal, 2=low), which in turn
	// mirror Plan 010's critical/normal/low Action Queue tiers.
	Priority int16
	// FencingToken increments on every claim. Not yet enforced by any
	// handler (no current task type runs long enough to need it — all are
	// quick Telegram API calls well under the per-task timeout) — carried
	// so a future long-running task type can check it before its final
	// side effect, per the plan's own "fencing only for the final side
	// effect of long tasks" scope, without a further schema change.
	FencingToken int64
	// DueAt is COALESCE(next_run_at, run_at) as of the claim — when this
	// task was actually supposed to fire. shared/scheduler's catch-up
	// policy (plan 018 §Phase C.4) uses it to decide whether a task
	// claimed long after it was due should still run (fire_late, the
	// default) or be skipped as stale.
	DueAt time.Time
}

// InsertScheduledTask schedules a task to run at runAt with the given
// priority (0=critical, 1=normal, 2=low). dedupKey is optional (nil = no
// dedup, the behavior every existing caller keeps); when set and a pending
// task with the same dedup_key already exists, the insert is skipped and
// (0, nil) is returned — the plan's "a caller that gets retried doesn't
// create a second task" contract. Callers that don't need the returned ID
// for a dedup'd Schedule call can safely ignore a 0.
func (s *Store) InsertScheduledTask(ctx context.Context, taskType string, payload []byte, runAt time.Time, priority int16, dedupKey *string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO scheduled_tasks (task_type, payload, run_at, priority, dedup_key)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (dedup_key) WHERE dedup_key IS NOT NULL DO NOTHING
		RETURNING id
	`, taskType, payload, runAt, priority, dedupKey).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// ClaimDueTasks atomically claims up to limit due tasks, highest priority
// first (0=critical, 1=normal, 2=low), then oldest run_at
// (COALESCE(next_run_at, run_at) <= now — a backoff-delayed retry checks
// its own next_run_at, a fresh task falls back to run_at; status pending,
// or stuck in "processing" past staleAfter — a worker that crashed
// mid-task) using SELECT ... FOR UPDATE SKIP LOCKED, so multiple
// action-worker replicas can poll concurrently without double-executing the
// same task in the normal case. Each claim bumps fencing_token and sets
// lease_until = now + staleAfter.
func (s *Store) ClaimDueTasks(ctx context.Context, limit int, staleAfter time.Duration) ([]ScheduledTask, error) {
	// The inner SELECT's ORDER BY only controls *which* rows the LIMIT
	// picks (correctly priority-first) — Postgres gives no ordering
	// guarantee at all for an UPDATE ... WHERE id IN (subquery) RETURNING
	// clause itself (confirmed: it came back in id/insertion order, not
	// priority order, live-tested against this project's own Postgres).
	// Wrapping the UPDATE in a CTE and re-sorting the outer plain SELECT
	// is the standard fix — a CTE materializes its rows as a real
	// relation, so the outer ORDER BY is guaranteed to actually apply.
	// Found live-testing an unrelated change: poll()'s own doc comment
	// claims tasks arrive "already ordered critical-first," which was
	// false — with the bounded concurrent pool (plan 018 Phase C.2) at
	// capacity, a low-priority task's goroutine could win a pool slot
	// ahead of a critical one claimed in the very same batch.
	rows, err := s.db.QueryContext(ctx, `
		WITH claimed AS (
			UPDATE scheduled_tasks SET
				status = 'processing',
				attempts = attempts + 1,
				fencing_token = fencing_token + 1,
				lease_until = NOW() + make_interval(secs => $2)
			WHERE id IN (
				SELECT id FROM scheduled_tasks
				WHERE COALESCE(next_run_at, run_at) <= NOW()
				  AND (status = 'pending' OR (status = 'processing' AND updated_at < NOW() - make_interval(secs => $2)))
				ORDER BY priority, run_at
				LIMIT $1
				FOR UPDATE SKIP LOCKED
			)
			RETURNING id, task_type, payload, attempts, priority, fencing_token, COALESCE(next_run_at, run_at) AS due_at
		)
		SELECT id, task_type, payload, attempts, priority, fencing_token, due_at
		FROM claimed
		ORDER BY priority, due_at
	`, limit, staleAfter.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tasks []ScheduledTask
	for rows.Next() {
		var t ScheduledTask
		if err := rows.Scan(&t.ID, &t.TaskType, &t.Payload, &t.Attempts, &t.Priority, &t.FencingToken, &t.DueAt); err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

// ClaimDueTasksByID attempts to claim exactly the given task IDs (plan 018
// §Phase C.3's Redis/Lua hot index: a candidate list from the ZSET, not a
// fresh scan). The same due-time and status gates as ClaimDueTasks still
// apply — a stale or already-claimed ID from the hot index simply isn't
// returned here, never incorrectly re-run. Safe to call with an empty ids.
func (s *Store) ClaimDueTasksByID(ctx context.Context, ids []int64, staleAfter time.Duration) ([]ScheduledTask, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	// Same CTE-wrapping fix as ClaimDueTasks — see its own comment for why
	// a plain UPDATE ... RETURNING can't be trusted to honor the inner
	// SELECT's ORDER BY.
	rows, err := s.db.QueryContext(ctx, `
		WITH claimed AS (
			UPDATE scheduled_tasks SET
				status = 'processing',
				attempts = attempts + 1,
				fencing_token = fencing_token + 1,
				lease_until = NOW() + make_interval(secs => $2)
			WHERE id IN (
				SELECT id FROM scheduled_tasks
				WHERE id = ANY($1)
				  AND COALESCE(next_run_at, run_at) <= NOW()
				  AND (status = 'pending' OR (status = 'processing' AND updated_at < NOW() - make_interval(secs => $2)))
				ORDER BY priority, run_at
				FOR UPDATE SKIP LOCKED
			)
			RETURNING id, task_type, payload, attempts, priority, fencing_token, COALESCE(next_run_at, run_at) AS due_at
		)
		SELECT id, task_type, payload, attempts, priority, fencing_token, due_at
		FROM claimed
		ORDER BY priority, due_at
	`, pq.Array(ids), staleAfter.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tasks []ScheduledTask
	for rows.Next() {
		var t ScheduledTask
		if err := rows.Scan(&t.ID, &t.TaskType, &t.Payload, &t.Attempts, &t.Priority, &t.FencingToken, &t.DueAt); err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

// MarkTaskDone marks a claimed task as successfully completed.
func (s *Store) MarkTaskDone(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE scheduled_tasks SET status = 'done' WHERE id = $1`, id)
	return err
}

// MarkTaskFailed records a failed attempt (plan 018 §Phase C.1). When dlq
// is true the task moves to the terminal 'dlq' status instead of 'pending'
// — no task retries forever silently once its caller-computed attempt
// budget is exhausted. Otherwise it stays 'pending' with next_run_at set
// to the caller's backoff-computed retry time (see
// shared/scheduler.backoffDuration, which owns the actual backoff math —
// this package is storage only). last_error is recorded either way, so a
// DLQ'd or currently-backing-off task's failure reason is visible without
// grepping logs.
func (s *Store) MarkTaskFailed(ctx context.Context, id int64, nextRunAt time.Time, lastError string, dlq bool) error {
	status := "pending"
	if dlq {
		status = "dlq"
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE scheduled_tasks SET status = $2, next_run_at = $3, last_error = $4 WHERE id = $1
	`, id, status, nextRunAt, lastError)
	return err
}

// DeleteOldScheduledTasks removes terminal rows past their retention window
// (plan 018 §Phase C.4) — 'done' rows older than doneAfter, 'dlq' rows
// older than dlqAfter (typically longer, since a dlq row is evidence of a
// task that needs investigating, not just routine completion history).
// Rows in every other status (pending/processing) are never touched here.
func (s *Store) DeleteOldScheduledTasks(ctx context.Context, doneAfter, dlqAfter time.Duration) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM scheduled_tasks
		WHERE (status = 'done' AND updated_at < NOW() - make_interval(secs => $1))
		   OR (status = 'dlq'  AND updated_at < NOW() - make_interval(secs => $2))
	`, doneAfter.Seconds(), dlqAfter.Seconds())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
