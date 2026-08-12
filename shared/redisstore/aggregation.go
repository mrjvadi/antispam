package redisstore

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	AggregateStatusSuccess = "success"
	AggregateStatusRetry   = "retry"
)

// AggregateBuffer implements the Action Aggregator's cross-process buffering
// (prog.md §18): every caller appends its request to a shared list keyed by
// the decision (e.g. group+message), and exactly one caller — whichever
// arrives first — is elected leader (via SETNX on a separate lock key) and
// is responsible for draining and executing the coalesced result once the
// aggregation window closes. Followers just buffer and return.
func (s *Store) AggregateBuffer(ctx context.Context, key string, reqJSON []byte, window time.Duration) (isLeader bool, err error) {
	listKey := fmt.Sprintf("agg:list:%s", key)
	lockKey := fmt.Sprintf("agg:lock:%s", key)
	ttl := window + time.Second

	pipe := s.rdb.Pipeline()
	pipe.RPush(ctx, listKey, reqJSON)
	pipe.Expire(ctx, listKey, ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, fmt.Errorf("aggregate buffer rpush: %w", err)
	}

	leader, err := s.rdb.SetNX(ctx, lockKey, "1", ttl).Result()
	if err != nil {
		return false, fmt.Errorf("aggregate buffer lock: %w", err)
	}
	return leader, nil
}

// AggregateDrain reads back and clears every buffered request for key —
// called once by the leader after the aggregation window closes.
func (s *Store) AggregateDrain(ctx context.Context, key string) ([][]byte, error) {
	listKey := fmt.Sprintf("agg:list:%s", key)
	// LRANGE followed by DEL has a loss window: a producer can append after
	// LRANGE and before DEL, and that request is then erased. Lua executes the
	// snapshot-and-delete as one Redis operation, so concurrent appends belong
	// to the next generation and are never lost.
	const drainScript = `
local values = redis.call('LRANGE', KEYS[1], 0, -1)
redis.call('DEL', KEYS[1])
return values
`
	vals, err := s.rdb.Eval(ctx, drainScript, []string{listKey}).Result()
	if err != nil {
		return nil, fmt.Errorf("aggregate drain: %w", err)
	}

	items, ok := vals.([]interface{})
	if !ok {
		return nil, fmt.Errorf("aggregate drain returned unexpected result %T", vals)
	}
	out := make([][]byte, len(items))
	for i, v := range items {
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("aggregate drain item %d has unexpected type %T", i, v)
		}
		out[i] = []byte(str)
	}
	return out, nil
}

// SetAggregateStatus publishes the outcome of the leader's execution for
// followers that are deliberately kept unacknowledged until the aggregate is
// complete. The short TTL prevents status keys from accumulating while still
// covering normal NATS redelivery latency.
func (s *Store) SetAggregateStatus(ctx context.Context, key, status string, ttl time.Duration) error {
	return s.rdb.Set(ctx, fmt.Sprintf("agg:status:%s", key), status, ttl).Err()
}

// WaitAggregateStatus waits for the leader to publish a terminal aggregate
// outcome. A missing status is treated as a still-running leader, not as
// success; callers must Nak on timeout so JetStream can redeliver safely.
// heartbeat, when supplied, is invoked on every poll tick (plan 007). A
// caller holding a message with an ack deadline shorter than timeout must
// pass one (e.g. msg.InProgress) or the broker will redeliver the message
// while this call is still blocked — this wait can legitimately outlast a
// single AckWait when the leader is slow.
func (s *Store) WaitAggregateStatus(ctx context.Context, key string, timeout time.Duration, heartbeat ...func()) (string, error) {
	statusKey := fmt.Sprintf("agg:status:%s", key)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	for {
		status, err := s.rdb.Get(ctx, statusKey).Result()
		if err == nil {
			return status, nil
		}
		if err != redis.Nil {
			return "", fmt.Errorf("aggregate status get: %w", err)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-timer.C:
			return "", fmt.Errorf("aggregate status timeout")
		case <-ticker.C:
			for _, hb := range heartbeat {
				hb()
			}
		}
	}
}
