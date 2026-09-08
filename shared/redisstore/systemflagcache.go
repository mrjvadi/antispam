package redisstore

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// systemflagcache.go caches pgstore.GetSystemFlag's result — a single
// fleet-wide boolean (currently only pgstore.FlagGlobalAutomationPause)
// checked by action-worker on EVERY automated ActionRequest across every
// horizontally-scaled instance, previously an uncached Postgres round
// trip on each one. Changes only through an explicit admin action
// (/globalpause, /globalresume → pgstore.SetSystemFlag), so this is the
// opposite traffic shape from most of this package's caches: extremely
// hot reads, vanishingly rare writes.
//
// One Redis key serves the whole fleet (not per-instance), so
// ClearSystemFlagCache called from wherever SetSystemFlag is called
// (cmdhandler/globaladmin.go's /globalpause and /globalresume) makes the
// new value visible to every action-worker instance's very next read —
// no per-instance propagation delay to reason about, unlike an
// in-process cache would have. systemFlagCacheTTL is only a safety net
// for the case an invalidation call itself is somehow lost (a crash
// between the Postgres write and the Redis DEL, a dropped Redis
// connection): normal operation never relies on it expiring.
const systemFlagCacheTTL = 30 * time.Second

func systemFlagCacheKey(key string) string {
	return fmt.Sprintf("sysflag:%s", key)
}

// GetSystemFlagCache returns a flag's cached value (found=false, no
// error, on a cache miss).
func (s *Store) GetSystemFlagCache(ctx context.Context, key string) (value bool, found bool, err error) {
	v, err := getScript.Run(ctx, s.rdb, []string{systemFlagCacheKey(key)}).Text()
	if err == redis.Nil {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return v == "1", true, nil
}

// SetSystemFlagCache populates the cache for a flag with a fresh
// systemFlagCacheTTL window.
func (s *Store) SetSystemFlagCache(ctx context.Context, key string, value bool) error {
	v := "0"
	if value {
		v = "1"
	}
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{systemFlagCacheKey(key)}, v, int(systemFlagCacheTTL.Seconds())).Result()
	return err
}

// ClearSystemFlagCache invalidates a flag's cached value — called
// immediately after pgstore.SetSystemFlag persists a new value
// (cmdhandler/globaladmin.go's /globalpause and /globalresume), so the
// very next GetSystemFlagCache call across the whole fleet misses and
// re-reads Postgres rather than serving the old value for up to
// systemFlagCacheTTL.
func (s *Store) ClearSystemFlagCache(ctx context.Context, key string) error {
	_, err := delScript.Run(ctx, s.rdb, []string{systemFlagCacheKey(key)}).Result()
	return err
}
