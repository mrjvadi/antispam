package redisstore

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// tabchicache.go caches pgstore.TabchiStatus's per-user result for
// message-analyzer's TabchiShouldBan (tabchi.go) — a genuine per-message
// hot path whenever a group has BlockTabchi on, previously an uncached
// Postgres round trip on every single message in every such group.
//
// TabchiStatus's three possible results ("", "watching", "confirmed" —
// "cleared" also possible but behaves like "confirmed" for caching
// purposes, both terminal) are all cached identically, including the
// empty string: unlike this file's cousin caches, an empty string here is
// a real, meaningful "never flagged" answer, not "nothing cached yet" —
// GetTabchiStatusCache's own found bool is what distinguishes a miss from
// a hit, exactly the way GetBlacklistCache distinguishes "not found" from
// a cached false. Storing "" as a Redis value round-trips through GET
// perfectly well (go-redis only reports redis.Nil for a genuinely absent
// key), so no sentinel encoding is needed.
//
// The TTL itself is the caller's choice (see message-analyzer's own
// tabchiStatusCacheTTL, tabchi.go), matching this store's usual
// convention of taking ttl as a parameter rather than fixing one here —
// same shape as SetRawGroupSettings/SetBotGroupPermsCache above.

func tabchiStatusKey(userID int64) string {
	return fmt.Sprintf("tabchi:status:%d", userID)
}

// GetTabchiStatusCache returns the cached status for a user
// (found=false, no error, on a cache miss — including a key that never
// existed and one that has since expired).
func (s *Store) GetTabchiStatusCache(ctx context.Context, userID int64) (status string, found bool, err error) {
	v, err := getScript.Run(ctx, s.rdb, []string{tabchiStatusKey(userID)}).Text()
	if err == redis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// SetTabchiStatusCache populates the cache for a user with a fresh
// tabchiStatusCacheTTL window.
func (s *Store) SetTabchiStatusCache(ctx context.Context, userID int64, status string, ttl time.Duration) error {
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{tabchiStatusKey(userID)}, status, int(ttl.Seconds())).Result()
	return err
}

// ClearTabchiStatusCache invalidates the cached status for a user —
// write-invalidation for every path that can change a user's tabchi
// status: pgstore.SetTabchiStatus (the admin override in
// cmdhandler/tabchipanel.go) and pgstore.RecordTabchiEvidence's
// auto-confirm transition (message-analyzer's recordTabchiEvidence,
// events-manager's checkProfileLinks and its own honeypot-evidence call
// in manager.go). Deleting the key rather than writing the new known
// value follows ClearBlacklistCache's own reasoning immediately below in
// that file's blacklist section: the next GetTabchiStatusCache call
// simply misses and re-reads Postgres, so this can never drift from
// whatever the write path actually persisted.
func (s *Store) ClearTabchiStatusCache(ctx context.Context, userID int64) error {
	_, err := delScript.Run(ctx, s.rdb, []string{tabchiStatusKey(userID)}).Result()
	return err
}
