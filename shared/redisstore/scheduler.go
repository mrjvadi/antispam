package redisstore

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// ── Timed Actions v2 hot index (plan 018 §Phase C.3) ────────────────────────
// A single ZSET (member=task_id, score=next_run_at as a unix timestamp) that
// lets shared/scheduler wake up for a due task in well under
// shared/scheduler's 5s Postgres poll interval. This is purely a hot cache
// on top of Postgres, which stays the sole source of truth: every op here
// is best-effort from the caller's side (shared/scheduler logs and falls
// straight back to its existing Postgres poll on any error) — losing this
// key, or Redis entirely, degrades latency, never correctness. Per the
// project's own standing rule, every op (even a plain ZADD) goes through
// redis.NewScript.

const schedDueKey = "sched:due"

var schedEnqueueDueScript = redis.NewScript(`
	redis.call('ZADD', KEYS[1], ARGV[1], ARGV[2])
	return redis.status_reply('OK')
`)

// schedDequeueDueWindowScript atomically reads and removes every member
// due at or before ARGV[1] (up to ARGV[2] of them) in one round trip — a
// plain ZRANGEBYSCORE followed by a separate ZREM would let two concurrent
// executors (e.g. two action-worker replicas) both read the same due
// window before either removes it, each then racing Postgres to claim the
// same task ID (harmless — Postgres SKIP LOCKED still only lets one win —
// but wasted work). Combining them into one script means only the
// executor that actually dequeued a given ID ever attempts to claim it.
var schedDequeueDueWindowScript = redis.NewScript(`
	local items = redis.call('ZRANGEBYSCORE', KEYS[1], '-inf', ARGV[1], 'LIMIT', 0, ARGV[2])
	if #items > 0 then
		redis.call('ZREM', KEYS[1], unpack(items))
	end
	return items
`)

// SchedEnqueueDue records that task id becomes due at nextRunAt. Call again
// with a new nextRunAt to reschedule (e.g. after a backoff retry) — ZADD
// on an existing member just updates its score, no separate remove needed.
func (s *Store) SchedEnqueueDue(ctx context.Context, id int64, nextRunAt time.Time) error {
	err := schedEnqueueDueScript.Run(ctx, s.rdb, []string{schedDueKey},
		nextRunAt.Unix(), strconv.FormatInt(id, 10)).Err()
	if err != nil {
		return fmt.Errorf("sched enqueue due script: %w", err)
	}
	return nil
}

// SchedDequeueDueWindow claims (removes) and returns up to limit task IDs
// due at or before now. A returned ID is a hint, not a guarantee — the
// caller must still claim it in Postgres (status/due-time checked there
// too), since this index can be stale (e.g. a task was already claimed by
// the regular Postgres poll before this ZSET entry aged out).
func (s *Store) SchedDequeueDueWindow(ctx context.Context, now time.Time, limit int) ([]int64, error) {
	res, err := schedDequeueDueWindowScript.Run(ctx, s.rdb, []string{schedDueKey}, now.Unix(), limit).Result()
	if err != nil {
		return nil, fmt.Errorf("sched dequeue due window script: %w", err)
	}
	items, ok := res.([]any)
	if !ok {
		return nil, nil
	}
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		str, ok := item.(string)
		if !ok {
			continue
		}
		id, err := strconv.ParseInt(str, 10, 64)
		if err != nil {
			continue
		}
		ids = append(ids, id)
	}
	return ids, nil
}
