package msganalyzer

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// realUserbotTestRedis connects to a real local Redis and skips cleanly
// when one isn't reachable — same convention as
// shared/redisstore/botregistry_visibility_test.go's realVisibilityTestRedis.
func realUserbotTestRedis(t *testing.T) *redisstore.Store {
	t.Helper()
	addr := "localhost:6379"
	client := redis.NewClient(&redis.Options{Addr: addr, DialTimeout: time.Second})
	if err := client.Ping(context.Background()).Err(); err != nil {
		client.Close()
		t.Skipf("Redis not available: %v", err)
	}
	client.Close()
	return redisstore.New(addr, "", 0, 0, 0)
}

// TestRefreshUserbotAccounts_RedisHitAvoidsPostgres pins the cache-aside
// contract refreshUserbotAccounts exists for: with a.pg left nil (no
// Postgres available at all — a real query would panic, not just cost an
// extra round trip), a Redis-cached snapshot must still be enough to
// populate userbotIDs correctly. If refreshUserbotAccounts ever fell
// through to a.pg on a Redis hit, this test would panic on the nil
// pointer instead of passing.
func TestRefreshUserbotAccounts_RedisHitAvoidsPostgres(t *testing.T) {
	redisStore := realUserbotTestRedis(t)
	ctx := context.Background()

	want := []int64{111, 222}
	if err := redisStore.SetUserbotAccountsCache(ctx, want, time.Minute); err != nil {
		t.Fatalf("SetUserbotAccountsCache: %v", err)
	}

	a := NewWithStore(nil)
	a.redisCache = redisStore
	// a.pg is deliberately left nil — see doc comment above.

	a.refreshUserbotAccounts(ctx)

	if !a.isUserbotAccount(111) || !a.isUserbotAccount(222) {
		t.Fatal("expected both cached ids to be immune after a Redis-only refresh")
	}
	if a.isUserbotAccount(333) {
		t.Fatal("expected an id absent from the cached set to not be immune")
	}
}

// TestRefreshUserbotAccounts_NilRedisAndPGIsANoOp proves the no-Redis,
// no-Postgres path (NewWithStore's usual test construction) degrades
// safely instead of panicking — isUserbotAccount must keep reporting
// false rather than crash the caller.
func TestRefreshUserbotAccounts_NilRedisAndPGIsANoOp(t *testing.T) {
	a := NewWithStore(nil)
	a.refreshUserbotAccounts(context.Background())
	if a.isUserbotAccount(1) {
		t.Fatal("expected no immunity with neither Redis nor Postgres configured")
	}
}

// A genuine Redis-miss-with-no-Postgres path is already covered at the
// cache layer itself (shared/redisstore/userbotaccountscache_test.go's
// TestUserbotAccountsCache_TTLExpiryReFetches proves GetUserbotAccountsCache
// correctly reports found=false once expired); not duplicated here to
// avoid a flaky dependency on this file's own test-execution order against
// the single shared "userbot:accounts" key the test above deliberately
// populates.
