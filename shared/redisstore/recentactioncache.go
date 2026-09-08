package redisstore

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// recentactioncache.go caches pgstore.RecentAutomatedActionExists —
// command-handler's recordModerationEvidence (moderationevidence.go) calls
// it on every manual admin moderation action (ban/mute/kick/warn) purely to
// derive the bot_missed classification (prog.md §32.4) it attaches to the
// evidence snapshot it publishes. It never gates or influences the
// moderation action itself.
//
// Bucket A audit's own conclusion for this call site: "a few seconds of
// staleness is harmless" — the worst case from a stale answer here is one
// manual action landing right at the edge of the bot's own automated
// response getting classified bot_missed=true when the bot in fact acted a
// few seconds earlier (or the reverse), a curiosity for the learning-worker
// domain miner to average out over many rows, never a moderation-
// correctness bug. That conclusion is what licenses a short, TTL-only
// cache: no write-side invalidation is wired here, deliberately — the
// audit_log rows this query reads are written by WriteAuditLog
// (shared/pgstore/store.go) from action-worker on every single automated
// action fleet-wide, and reaching into that service to hook an
// invalidation call for a cache whose entire justification is "staleness
// doesn't matter" would be more complexity than the win is worth. Same
// shape of tradeoff fleetaccountcache.go's own doc comment reasons through
// for skipping invalidation there.
const recentAutomatedActionCacheTTL = 5 * time.Second

func recentAutomatedActionCacheKey(groupID, userID int64) string {
	return fmt.Sprintf("recentaction:%d:%d", groupID, userID)
}

// GetRecentAutomatedActionCache returns the cached
// RecentAutomatedActionExists result for a (group, user) pair (found=false,
// no error, on a cache miss — including a value that never existed and one
// that has since expired).
func (s *Store) GetRecentAutomatedActionCache(ctx context.Context, groupID, userID int64) (exists bool, found bool, err error) {
	v, err := getScript.Run(ctx, s.rdb, []string{recentAutomatedActionCacheKey(groupID, userID)}).Text()
	if err == redis.Nil {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return v == "1", true, nil
}

// SetRecentAutomatedActionCache populates the cache for a (group, user)
// pair with a fresh recentAutomatedActionCacheTTL window.
func (s *Store) SetRecentAutomatedActionCache(ctx context.Context, groupID, userID int64, exists bool, ttl time.Duration) error {
	v := "0"
	if exists {
		v = "1"
	}
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{recentAutomatedActionCacheKey(groupID, userID)}, v, int(ttl.Seconds())).Result()
	return err
}
