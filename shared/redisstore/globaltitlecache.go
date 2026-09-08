package redisstore

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// globaltitlecache.go caches mongostore.GetGlobalTitle for command-handler's
// globalTitle (cmdhandler/titles.go), which resolveTitle calls on every
// /info and /id invocation (info.go) — public, member-triggerable commands,
// not admin-only, so this runs on ordinary group traffic rather than a
// narrow privileged surface.
//
// A fleet-wide title only ever changes through SetGlobalTitle
// (globaladmin.go's /globaltitle, super-admin-only) or DeleteGlobalTitle —
// "changes at super-admin whim, essentially never" per the Bucket A audit's
// own framing for this call site. globalTitleCacheTTL is picked toward the
// long end of that framing's suggested range (a minute to several minutes):
// three minutes meaningfully cuts Mongo load from repeated /info /id calls
// in an active group while staying short enough that a super admin who just
// retitled someone doesn't have to reason about propagation at all — write-
// side invalidation (ClearGlobalTitleCache) already makes the change visible
// immediately anyway, so the TTL only matters as the safety net for a lost
// invalidation call.
//
// An empty cached title is a real, meaningful answer here ("this user has
// no global title"), not indistinguishable from "nothing cached yet" —
// same wrinkle tabchicache.go's own doc comment describes, and resolved
// the same way: only the found bool (backed by go-redis's own redis.Nil
// distinction) tells a miss apart from a cached empty string.
const globalTitleCacheTTL = 3 * time.Minute

func globalTitleCacheKey(userID int64) string {
	return fmt.Sprintf("globaltitle:%d", userID)
}

// GetGlobalTitleCache returns the cached global title for a user
// (found=false, no error, on a cache miss).
func (s *Store) GetGlobalTitleCache(ctx context.Context, userID int64) (title string, found bool, err error) {
	v, err := getScript.Run(ctx, s.rdb, []string{globalTitleCacheKey(userID)}).Text()
	if err == redis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// SetGlobalTitleCache populates the cache for a user with a fresh
// globalTitleCacheTTL window. title == "" is a valid, cacheable "no global
// title" answer (see this file's own doc comment).
func (s *Store) SetGlobalTitleCache(ctx context.Context, userID int64, title string) error {
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{globalTitleCacheKey(userID)}, title, int(globalTitleCacheTTL.Seconds())).Result()
	return err
}

// ClearGlobalTitleCache invalidates the cached title for a user —
// write-invalidation for both SetGlobalTitle (globaladmin.go's
// /globaltitle) and DeleteGlobalTitle, so the very next
// GetGlobalTitleCache call sees the new title (or its absence) rather than
// serving a stale one for up to globalTitleCacheTTL.
func (s *Store) ClearGlobalTitleCache(ctx context.Context, userID int64) error {
	_, err := delScript.Run(ctx, s.rdb, []string{globalTitleCacheKey(userID)}).Result()
	return err
}
