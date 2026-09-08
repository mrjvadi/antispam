package redisstore

import (
	"context"
	"fmt"

	"github.com/redis/go-redis/v9"
)

// sweepcursor.go backs the round-robin position used by action-worker's
// periodic per-group sweeps (adminreconcile.go's admin-drift sweep,
// chatstatussweep.go's ChatFullInfo sweep) — split into its own file rather
// than added to store.go, matching this project's own file-organization
// standing rule (a distinct concern from every other helper in that file).
//
// Bug this fixes (found 2026-09-07): each sweep used to keep its rotation
// position in an `int` field on the actionworker.Worker struct itself. Under
// horizontal scaling, a Redis SETNX-style dedup key already ensures at most
// one instance's tick actually executes a given sweep run — but WHICH
// instance wins a given tick is not fixed, and each instance has its own,
// independently-progressing in-process counter. An instance that rarely wins
// a tick sits with its local cursor stuck near 0 forever, while a
// frequently-winning instance's cursor races ahead — the fleet's sweep
// coverage becomes uneven (some groups swept far more than others) instead
// of a clean rotation across every group. Moving the position itself into
// Redis (this file) — not just the "who gets to run this tick" dedup — makes
// every tick, regardless of which instance wins it, advance the one shared
// position.

// getAndAdvanceCursorScript atomically reads a persistent, ever-increasing
// counter, computes this tick's index into a group list of the CALLER's
// reported current length, advances the stored counter by one, and returns
// the index to use this tick.
//
// Deliberately stores the raw, ever-increasing counter rather than a value
// already reduced modulo the group count: the group list's length can change
// between ticks (groups added/removed), and reducing at write time would
// bake in whatever length happened to be current on that particular write,
// which could then be a stale, out-of-range index against a later, shorter
// list. Reducing at READ time instead — `cur % groupCount`, with groupCount
// always the caller's just-fetched, current list length — guarantees the
// returned index is valid for the list length in effect *this* tick, no
// matter how much the list has grown or shrunk since the counter was last
// advanced. No clamping is needed: Lua/Redis's `%` on two non-negative
// numbers always yields a value in [0, groupCount), which is by construction
// always a valid slice index for a list of that same length. groupCount <= 0
// (e.g. a caller that raced past its own "no groups" check) is rejected
// rather than dividing by zero.
//
// The counter itself is stored without a TTL — unlike almost every other key
// in this package, this position must never silently reset just because the
// sweep went quiet for a while (an idle fleet, a disabled sweep re-enabled
// weeks later): losing it would restart the rotation from group 0 and revive
// the exact uneven-coverage bug this file exists to fix.
var getAndAdvanceCursorScript = redis.NewScript(`
	local groupCount = tonumber(ARGV[1])
	if not groupCount or groupCount <= 0 then
		return redis.error_reply('sweep cursor: groupCount must be positive')
	end
	local cur = tonumber(redis.call('GET', KEYS[1]))
	if not cur then
		cur = 0
	end
	redis.call('SET', KEYS[1], cur + 1)
	return cur % groupCount
`)

func sweepCursorKey(name string) string {
	return fmt.Sprintf("sweepcursor:%s", name)
}

// GetAndAdvanceCursor returns the next round-robin position to use this
// tick for the sweep identified by key (one fixed key per independent sweep
// — e.g. admin-reconcile and chat-status use two distinct keys so their
// rotations never share position, exactly as their separate in-process
// fields used to), and atomically advances the shared counter so the next
// caller — whichever action-worker instance wins the NEXT tick's dedup claim
// — continues the rotation instead of restarting it.
//
// groupCount must be the caller's own just-fetched len(groupIDs) for this
// tick (callers must not invoke this with groupCount <= 0 — check
// len(groupIDs) == 0 first and skip the tick entirely, same as before this
// change). The returned position is always in [0, groupCount).
func (s *Store) GetAndAdvanceCursor(ctx context.Context, key string, groupCount int) (position int64, err error) {
	if groupCount <= 0 {
		return 0, fmt.Errorf("sweep cursor %q: groupCount must be positive, got %d", key, groupCount)
	}
	n, err := getAndAdvanceCursorScript.Run(ctx, s.rdb, []string{sweepCursorKey(key)}, groupCount).Int64()
	if err != nil {
		return 0, fmt.Errorf("sweep cursor %q script: %w", key, err)
	}
	return n, nil
}
