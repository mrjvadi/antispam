// Package scheduler centralizes durable delayed operations (prog.md §22) —
// replacing unmanaged in-process `go func(){ time.Sleep(...) }()` timers
// (action-worker's warn-message auto-delete, sybil-detection's raid
// auto-reopen) with a Postgres-backed queue so a service restart doesn't
// silently lose a pending operation. Any service can Schedule a task; only
// the service that registers handlers and calls Run actually executes them
// — in this project that's action-worker, since it already holds the
// Telegram clients every handler needs.
package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/adaptivepool"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// TaskHandler executes one due task. Handlers must be idempotent (prog.md
// §22) — ClaimDueTasks can redeliver a task that crashed mid-processing,
// and the bounded concurrent pool (plan 018 §Phase C.2) can now run
// several handlers in parallel, so two attempts at the same task can, in
// rare races, briefly overlap in time as well.
type TaskHandler func(ctx context.Context, payload []byte) error

type Store struct {
	pg           *pgstore.Store
	log          *logger.Logger
	handlers     map[string]TaskHandler
	pollInterval time.Duration
	batchSize    int
	maxAttempts  int
	staleAfter   time.Duration
	// backoffBase/backoffCap parameterize backoffDuration (plan 018 §Phase
	// C.1) — not yet exposed via New()'s signature (no caller needs a
	// non-default value today); change here if a future per-type override
	// is wanted, per the master plan's own "attempts سقف‌دار per-type"
	// note, not built this pass.
	backoffBase time.Duration
	backoffCap  time.Duration
	// pool bounds how many handlers run concurrently (plan 018 §Phase C.2
	// — "ظرفیت از بودجهٔ Plan 010"), replacing the old one-poll-tick-at-a-
	// time serial loop. taskTimeout caps a single handler call so one slow
	// Telegram API call can't stall the whole pool.
	pool        *adaptivepool.Limiter
	taskTimeout time.Duration
	// hot is the optional Redis/Lua hot index (plan 018 §Phase C.3) — nil
	// by default (every existing deployment keeps today's behavior: the
	// 5s Postgres poll only) until a caller opts in via EnableHotIndex.
	// It is purely a latency optimization: Postgres stays the sole source
	// of truth, and every op against hot is best-effort from the caller's
	// side — an error here only means "didn't wake up early," never "lost
	// the task."
	hot             *redisstore.Store
	hotPollInterval time.Duration
	// catchUp holds per-task-type stale-catch-up policies (plan 018
	// §Phase C.4) — code-registered, not a DB column (see catchup.go's own
	// doc comment for why). A task type absent from this map keeps
	// FireLate, today's actual behavior for every existing handler.
	catchUp map[string]catchUpEntry
	// retention* parameterize the scheduler's own periodic cleanup of
	// terminal rows (plan 018 §Phase C.4, retention.go) — not yet exposed
	// via New()'s signature, same "no caller needs a non-default value
	// today" reasoning as backoffBase/backoffCap above.
	retentionInterval  time.Duration
	retentionDoneAfter time.Duration
	retentionDLQAfter  time.Duration
}

func New(pg *pgstore.Store, log *logger.Logger) *Store {
	return &Store{
		pg:           pg,
		log:          log,
		handlers:     map[string]TaskHandler{},
		pollInterval: 5 * time.Second,
		batchSize:    50,
		maxAttempts:  5,
		staleAfter:   2 * time.Minute,
		backoffBase:  5 * time.Second,
		backoffCap:   5 * time.Minute,
		// 20 concurrent handlers is a conservative starting budget — every
		// registered handler today is a single quick Telegram API call
		// (delete/kick/mute/edit), not a batch job; adaptivepool.Limiter's
		// SetLimit lets a future observe-mode controller (Plan 010) resize
		// this at runtime without restarting the service.
		pool:            adaptivepool.NewLimiter(1, 20, 100),
		taskTimeout:     30 * time.Second,
		hotPollInterval: 1 * time.Second,
		catchUp:         map[string]catchUpEntry{},
		// 7d/30d mirror the plan's own "done: >7 روز" example; dlq gets a
		// longer window since (absent a "resolved" flag on this table —
		// see DeleteOldScheduledTasks's own doc comment) it's the only
		// signal that a dlq row has had time to be investigated.
		retentionInterval:  24 * time.Hour,
		retentionDoneAfter: 7 * 24 * time.Hour,
		retentionDLQAfter:  30 * 24 * time.Hour,
	}
}

// EnableHotIndex opts this Store into the Redis/Lua hot index (plan 018
// §Phase C.3) — Run will additionally poll Redis every hotPollInterval
// (default 1s) for tasks due sooner than the next 5s Postgres poll tick
// would catch. Call before Run; a nil rdb is a no-op (keeps the
// Postgres-only behavior every existing caller already has).
func (s *Store) EnableHotIndex(rdb *redisstore.Store) {
	s.hot = rdb
}

// Schedule durably persists a task to run at runAt — safe to call from any
// service; only the process(es) running Run() with a matching Register()
// will ever execute it. Every existing call site omits opts and keeps
// today's behavior: PriorityNormal, no dedup.
func (s *Store) Schedule(ctx context.Context, taskType string, payload any, runAt time.Time, opts ...ScheduleOption) error {
	o := scheduleOptions{priority: PriorityNormal}
	for _, opt := range opts {
		opt(&o)
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal scheduled task payload: %w", err)
	}
	id, err := s.pg.InsertScheduledTask(ctx, taskType, b, runAt, int16(o.priority), o.dedupKey)
	if err != nil {
		return err
	}
	if id != 0 { // 0 means a dedup collision skipped the insert — nothing new to index
		s.enqueueHot(ctx, id, runAt)
	}
	return nil
}

// enqueueHot best-effort mirrors a task into the Redis hot index. Failure
// is logged and swallowed — Postgres already durably holds the task, so a
// Redis error here only costs the latency win, never the task itself.
func (s *Store) enqueueHot(ctx context.Context, id int64, nextRunAt time.Time) {
	if s.hot == nil {
		return
	}
	if err := s.hot.SchedEnqueueDue(ctx, id, nextRunAt); err != nil {
		s.log.Warn("scheduler: redis hot index enqueue failed, task still safe in postgres",
			logger.Int64("task_id", id), logger.Error(err))
	}
}

// Register associates a task type with the handler that executes it. Must
// be called before Run; typically once per task type at service startup.
func (s *Store) Register(taskType string, handler TaskHandler) {
	s.handlers[taskType] = handler
}

// Run polls for and executes due tasks until ctx is cancelled — call it as
// a background goroutine from the one service that registered handlers.
// When EnableHotIndex was called, a second faster loop also runs against
// the Redis hot index; the Postgres poll above keeps running unchanged
// regardless, so a Redis outage never costs more than falling back to
// today's 5s-worst-case latency.
func (s *Store) Run(ctx context.Context) {
	if s.hot != nil {
		go s.runHotLoop(ctx)
	}
	s.startRetention(ctx)
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.poll(ctx)
		}
	}
}

func (s *Store) runHotLoop(ctx context.Context) {
	ticker := time.NewTicker(s.hotPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.hotPoll(ctx)
		}
	}
}

// hotPoll asks Redis which task IDs look due, then re-verifies each one in
// Postgres via ClaimDueTasksByID before running it — the ZSET is only ever
// a hint (plan 018 §Phase C.3). Any error here (Redis unreachable, etc.) is
// logged and swallowed; the regular Postgres poll ticker is a completely
// separate loop and keeps running unaffected.
func (s *Store) hotPoll(ctx context.Context) {
	ids, err := s.hot.SchedDequeueDueWindow(ctx, time.Now(), s.batchSize)
	if err != nil {
		s.log.Warn("scheduler: redis hot index unavailable, relying on postgres poll", logger.Error(err))
		return
	}
	if len(ids) == 0 {
		return
	}
	tasks, err := s.pg.ClaimDueTasksByID(ctx, ids, s.staleAfter)
	if err != nil {
		s.log.Warn("scheduler: claim due tasks by id failed", logger.Error(err))
		return
	}
	for _, t := range tasks {
		go s.runTask(ctx, t)
	}
}

// poll claims a batch of due tasks (already ordered critical-first by
// ClaimDueTasks) and dispatches each to the bounded concurrent pool. It
// returns as soon as every task has been handed off — it does not wait for
// them to finish, so a slow handler in one task never delays claiming (and
// starting) the next poll tick's batch.
func (s *Store) poll(ctx context.Context) {
	tasks, err := s.pg.ClaimDueTasks(ctx, s.batchSize, s.staleAfter)
	if err != nil {
		s.log.Warn("scheduler: claim due tasks failed", logger.Error(err))
		return
	}
	for _, t := range tasks {
		go s.runTask(ctx, t)
	}
}

// runTask acquires a pool permit, then runs the task's handler under a
// per-task timeout. Acquire blocking on a full pool is itself the desired
// concurrency cap (plan 018 §Phase C.2) — the task stays claimed
// ('processing') in Postgres while it waits, so nothing else can pick it up
// meanwhile; if ctx is cancelled (service shutdown) while still waiting for
// a permit, the task is simply left claimed and gets reclaimed once
// staleAfter elapses, same as a crash mid-task today.
func (s *Store) runTask(ctx context.Context, t pgstore.ScheduledTask) {
	if entry, ok := s.catchUp[t.TaskType]; ok && shouldSkipStale(entry, t.DueAt, time.Now()) {
		s.skipStaleTask(ctx, t)
		return
	}
	if err := s.pool.Acquire(ctx); err != nil {
		s.log.Warn("scheduler: pool acquire failed, task left claimed for staleAfter reclaim",
			logger.String("task_type", t.TaskType), logger.Int64("task_id", t.ID), logger.Error(err))
		return
	}
	defer s.pool.Release()

	taskCtx, cancel := context.WithTimeout(ctx, s.taskTimeout)
	defer cancel()

	handler, ok := s.handlers[t.TaskType]
	if !ok {
		s.failTask(ctx, t, fmt.Errorf("no handler registered for task type %q", t.TaskType))
		return
	}
	if err := handler(taskCtx, t.Payload); err != nil {
		s.failTask(ctx, t, err)
		return
	}
	_ = s.pg.MarkTaskDone(ctx, t.ID)
}

// failTask records a failed attempt (plan 018 §Phase C.1): DLQ once the
// task's attempt budget is exhausted (terminal, never retried again),
// otherwise rescheduled with exponential backoff + jitter so a burst of
// same-tick failures doesn't retry in lockstep against Postgres.
func (s *Store) failTask(ctx context.Context, t pgstore.ScheduledTask, taskErr error) {
	dlq := t.Attempts >= s.maxAttempts
	next := time.Now().Add(backoffDuration(t.Attempts, s.backoffBase, s.backoffCap))
	if err := s.pg.MarkTaskFailed(ctx, t.ID, next, taskErr.Error(), dlq); err != nil {
		s.log.Warn("scheduler: mark task failed write failed", logger.Error(err))
	}
	if dlq {
		tasksDLQ.WithLabelValues(t.TaskType).Inc()
		s.log.Error("scheduler: task exhausted retry budget, moved to dlq",
			logger.String("task_type", t.TaskType), logger.Int64("task_id", t.ID),
			logger.Int("attempts", t.Attempts), logger.Error(taskErr))
		return
	}
	tasksRetried.WithLabelValues(t.TaskType).Inc()
	s.log.Warn("scheduler: task failed, will retry with backoff",
		logger.String("task_type", t.TaskType), logger.Int64("task_id", t.ID),
		logger.Int("attempts", t.Attempts), logger.Any("next_run_at", next), logger.Error(taskErr))
	// Keep the hot index's view in sync with the new next_run_at — plan
	// 018 §Phase C.3's "next_run_at جدید در هر دو لایه" (both layers).
	// Skipping this on a DLQ'd task is correct, not an oversight: DLQ is
	// terminal, so there is no future next_run_at to index.
	s.enqueueHot(ctx, t.ID, next)
}
