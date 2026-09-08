package dispatcher

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// botpermscache_test.go covers plan 091 phase 3 item 3's botPermsCache —
// converted 2026-09-07 from an in-process map to a Redis-backed cache (see
// botpermscache.go's own doc comment for why). The Postgres half
// (botGroupPermsSource) stays a fake, matching this codebase's existing
// convention for anything that would otherwise need a live Postgres in a
// unit test; the Redis half now exercises a real local Redis, skipping
// cleanly when one isn't reachable — mirroring
// shared/redisstore/botregistry_visibility_test.go's own
// realVisibilityTestRedis(t) helper (that package can't be imported
// directly from here for a single helper, so it's duplicated, same as that
// file's own doc comment explains for its situation).

func realBotPermsTestRedis(t *testing.T) *redisstore.Store {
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

// testGroupID returns a fresh int64 per call so concurrently-run tests (and
// repeated runs against the same real Redis instance) never collide on a
// leftover key from a previous run/test.
func testGroupID() int64 {
	return time.Now().UnixNano()
}

type fakePermsSource struct {
	calls int64
	perms []pgstore.BotGroupPermission
	err   error
}

func (f *fakePermsSource) GetBotGroupPermissions(ctx context.Context, groupID int64) ([]pgstore.BotGroupPermission, error) {
	atomic.AddInt64(&f.calls, 1)
	return f.perms, f.err
}

func TestBotPermsCache_HitAvoidsSecondCall(t *testing.T) {
	redis := realBotPermsTestRedis(t)
	groupID := testGroupID()
	fp := &fakePermsSource{perms: []pgstore.BotGroupPermission{{BotID: 42, GroupID: groupID}}}
	c := newBotPermsCache(fp, redis, time.Second)

	for i := 0; i < 5; i++ {
		perms, err := c.get(context.Background(), groupID)
		if err != nil {
			t.Fatalf("get() error = %v", err)
		}
		if len(perms) != 1 || perms[0].BotID != 42 {
			t.Fatalf("get() = %+v, want one entry with BotID=42", perms)
		}
	}
	if got := atomic.LoadInt64(&fp.calls); got != 1 {
		t.Errorf("underlying GetBotGroupPermissions called %d times, want exactly 1", got)
	}
}

func TestBotPermsCache_ExpiresAfterTTL(t *testing.T) {
	redis := realBotPermsTestRedis(t)
	groupID := testGroupID()
	fp := &fakePermsSource{perms: []pgstore.BotGroupPermission{{BotID: 1, GroupID: groupID}}}
	// setWithTTLScript's EX floor is whole seconds (int(ttl.Seconds())), so
	// this can't go below 1s against a real Redis — see
	// shared/redisstore/botpermscache_test.go's identical note.
	c := newBotPermsCache(fp, redis, time.Second)

	if _, err := c.get(context.Background(), groupID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := c.get(context.Background(), groupID); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(&fp.calls); got != 2 {
		t.Errorf("underlying GetBotGroupPermissions called %d times, want 2", got)
	}
}

func TestBotPermsCache_DisabledWhenTTLNotPositive(t *testing.T) {
	redis := realBotPermsTestRedis(t)
	groupID := testGroupID()
	fp := &fakePermsSource{perms: []pgstore.BotGroupPermission{{BotID: 1, GroupID: groupID}}}
	c := newBotPermsCache(fp, redis, 0)

	for i := 0; i < 3; i++ {
		if _, err := c.get(context.Background(), groupID); err != nil {
			t.Fatal(err)
		}
	}
	if got := atomic.LoadInt64(&fp.calls); got != 3 {
		t.Errorf("underlying GetBotGroupPermissions called %d times, want 3 (ttl<=0 must disable caching)", got)
	}
}

// TestBotPermsCache_NilRedisFallsThroughToSource pins the same fail-open
// shape as ttl<=0: a nil redis (never wired, or unreachable at New() time)
// must never panic, only bypass the cache entirely.
func TestBotPermsCache_NilRedisFallsThroughToSource(t *testing.T) {
	groupID := testGroupID()
	fp := &fakePermsSource{perms: []pgstore.BotGroupPermission{{BotID: 1, GroupID: groupID}}}
	c := newBotPermsCache(fp, nil, time.Second)

	for i := 0; i < 3; i++ {
		if _, err := c.get(context.Background(), groupID); err != nil {
			t.Fatal(err)
		}
	}
	if got := atomic.LoadInt64(&fp.calls); got != 3 {
		t.Errorf("underlying GetBotGroupPermissions called %d times, want 3 (nil redis must disable caching, not panic)", got)
	}
}

func TestBotPermsCache_DoesNotCacheErrors(t *testing.T) {
	redis := realBotPermsTestRedis(t)
	groupID := testGroupID()
	wantErr := errors.New("boom")
	fp := &fakePermsSource{err: wantErr}
	c := newBotPermsCache(fp, redis, time.Second)

	for i := 0; i < 3; i++ {
		_, err := c.get(context.Background(), groupID)
		if !errors.Is(err, wantErr) {
			t.Fatalf("get() error = %v, want %v", err, wantErr)
		}
	}
	if got := atomic.LoadInt64(&fp.calls); got != 3 {
		t.Errorf("underlying GetBotGroupPermissions called %d times, want 3 (an error must never be cached)", got)
	}
}

// TestIsRegisteredBot_NilBotPermsFailsOpen pins the exact regression this
// cache's addition could have introduced: every existing test in this
// package that constructs a bare &Dispatcher{} (digiantilocks_test.go's
// "guest_bot" case included) never calls New(), so botPerms is nil — this
// must fail open (true) exactly like the pre-existing d.pg == nil guard,
// never a nil-pointer panic.
func TestIsRegisteredBot_NilBotPermsFailsOpen(t *testing.T) {
	d := &Dispatcher{}
	if !d.isRegisteredBot(context.Background(), 1, 2) {
		t.Error("isRegisteredBot with nil pg/botPerms = false, want true (fail open)")
	}
}

func TestBotPermsCache_ConcurrentAccessIsRaceFree(t *testing.T) {
	redis := realBotPermsTestRedis(t)
	baseGroupID := testGroupID()
	fp := &fakePermsSource{perms: []pgstore.BotGroupPermission{{BotID: 1, GroupID: baseGroupID}}}
	c := newBotPermsCache(fp, redis, time.Second)

	done := make(chan struct{})
	for g := 0; g < 8; g++ {
		go func(groupID int64) {
			defer func() { done <- struct{}{} }()
			for i := 0; i < 200; i++ {
				if _, err := c.get(context.Background(), groupID); err != nil {
					t.Errorf("get() error = %v", err)
				}
			}
		}(baseGroupID + int64(g%4))
	}
	for g := 0; g < 8; g++ {
		<-done
	}
}
