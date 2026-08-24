package redisstore

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// toggleusage.go tracks how often each /panel toggle is actually pressed in
// a group, so the panel can float the ones that group really uses to the
// top (2026-08-22 user request: "براساس تعداد کلیک دکمه ها تغییر کنه یعنی
// بیشترین استفاده ها بیاد اول").
//
// A sorted set is the natural fit: the score *is* the press count, and the
// ordering the panel needs comes straight back from ZREVRANGE with no
// sorting on our side.
//
// Per group, not global. Different groups moderate different things, and a
// busy group's habits should not reorder a quiet one's panel.

// toggleUsageTTL bounds how long a group's habits keep influencing its
// panel. Long enough that ordering stays stable for a group that configures
// things a few times a month; short enough that a group which changes what
// it moderates is not stuck with last season's layout forever.
const toggleUsageTTL = 90 * 24 * time.Hour

// recordToggleUseScript increments one toggle's counter and refreshes the
// set's TTL in a single round trip. Two separate calls could leave the key
// with no expiry at all if the process died between them — the same bug
// incrMessageCountScript was written to close.
var recordToggleUseScript = redis.NewScript(`
	redis.call('ZINCRBY', KEYS[1], 1, ARGV[2])
	redis.call('EXPIRE', KEYS[1], ARGV[1])
	return redis.status_reply('OK')
`)

// topToggleUsageScript returns every tracked toggle key for a group,
// most-pressed first.
var topToggleUsageScript = redis.NewScript(`
	return redis.call('ZREVRANGE', KEYS[1], 0, -1)
`)

func toggleUsageKey(groupID int64) string {
	return fmt.Sprintf("panel:toggleuse:%d", groupID)
}

// RecordToggleUse counts one press of a panel toggle.
//
// Best-effort by design — the caller ignores the error. Losing a press
// costs nothing but a slightly staler ordering, and a panel that refuses to
// toggle because a counter could not be written would be far worse than one
// whose buttons are in a stale order.
func (s *Store) RecordToggleUse(ctx context.Context, groupID int64, key string) error {
	return recordToggleUseScript.Run(ctx, s.rdb,
		[]string{toggleUsageKey(groupID)},
		int64(toggleUsageTTL.Seconds()), key,
	).Err()
}

// ToggleUsageOrder returns this group's toggle keys ordered by press count,
// most-used first. Keys the group has never pressed are simply absent — the
// caller keeps them in their original order behind the ranked ones.
//
// An empty result (no history, or Redis unavailable) means "no opinion",
// which the panel renders as its normal static order.
func (s *Store) ToggleUsageOrder(ctx context.Context, groupID int64) ([]string, error) {
	res, err := topToggleUsageScript.Run(ctx, s.rdb, []string{toggleUsageKey(groupID)}).Result()
	if err != nil {
		if err == redis.Nil {
			return nil, nil
		}
		return nil, err
	}
	raw, ok := res.([]any)
	if !ok {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if str, ok := v.(string); ok {
			out = append(out, str)
		}
	}
	return out, nil
}
