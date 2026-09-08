package redisstore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/redis/go-redis/v9"
)

// userbotaccountscache.go backs message-analyzer's periodic
// refreshUserbotAccounts loop (services/message-analyzer/msganalyzer/
// analyzer.go), NOT the per-message isUserbotAccount hot path — that hot
// path stays a pure in-memory atomic.Pointer[map[int64]struct{}] read with
// zero Redis round trips, since it runs on every single text/media event
// the whole fleet processes and a Redis call there would be a latency
// regression, not an improvement.
//
// What this cache buys instead: every services/userbot-pool account id
// (pgstore.ListUserbotAccountIDs) is already a read-mostly reflection of
// Postgres that every replica already converges to identically — the
// standing no-in-process-cross-instance-state rule applies here in its
// softer form (consistency risk is low, per this cache's own introduction
// discussion), but every replica independently re-polling Postgres on its
// own uncoordinated 60s schedule (userbotRefreshInterval) still means N
// separate Postgres queries per window and no shared convergence point.
// This cache makes the *first* replica whose local TTL lapses do the one
// real Postgres query and publish the result; every other replica's own
// next tick then gets a cheap Redis hit instead of its own independent
// Postgres round trip, converging on the identical snapshot rather than
// N independently-timed ones.
func userbotAccountsCacheKey() string {
	return "userbot:accounts"
}

// GetUserbotAccountsCache returns the cached userbot account id list
// (found=false, no error, on a cache miss — including a key that never
// existed and one that has since expired).
func (s *Store) GetUserbotAccountsCache(ctx context.Context) (ids []int64, found bool, err error) {
	v, err := getScript.Run(ctx, s.rdb, []string{userbotAccountsCacheKey()}).Text()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var out []int64
	if err := json.Unmarshal([]byte(v), &out); err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// SetUserbotAccountsCache populates the cache with a fresh ttl window —
// the caller (refreshUserbotAccounts) passes a ttl comfortably longer than
// its own poll interval, so every other replica's next tick lands well
// inside the window this write just opened.
func (s *Store) SetUserbotAccountsCache(ctx context.Context, ids []int64, ttl time.Duration) error {
	if ids == nil {
		ids = []int64{}
	}
	blob, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = setWithTTLScript.Run(ctx, s.rdb, []string{userbotAccountsCacheKey()}, blob, int(ttl.Seconds())).Result()
	return err
}
