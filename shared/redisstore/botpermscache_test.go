package redisstore

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// realBotPermsCacheTestRedis mirrors botregistry_visibility_test.go's own
// realVisibilityTestRedis(t) helper (localhost:6379, skip cleanly if
// unreachable) — duplicated per-file in this package rather than shared,
// matching that file's own precedent.
func realBotPermsCacheTestRedis(t *testing.T) *Store {
	t.Helper()
	addr := "localhost:6379"
	client := redis.NewClient(&redis.Options{Addr: addr, DialTimeout: time.Second})
	if err := client.Ping(context.Background()).Err(); err != nil {
		client.Close()
		t.Skipf("Redis not available: %v", err)
	}
	client.Close()
	return New(addr, "", 0, 0, 0)
}

func TestBotGroupPermsCache_RoundTrips(t *testing.T) {
	s := realBotPermsCacheTestRedis(t)
	ctx := context.Background()
	groupID := time.Now().UnixNano()

	want := []pgstore.BotGroupPermission{
		{BotID: 1, GroupID: groupID, CanDelete: true},
		{BotID: 2, GroupID: groupID, CanRestrict: true},
	}
	if err := s.SetBotGroupPermsCache(ctx, groupID, want, time.Minute); err != nil {
		t.Fatalf("SetBotGroupPermsCache: %v", err)
	}

	got, found, err := s.GetBotGroupPermsCache(ctx, groupID)
	if err != nil {
		t.Fatalf("GetBotGroupPermsCache: %v", err)
	}
	if !found {
		t.Fatal("expected found=true after a write")
	}
	if len(got) != len(want) {
		t.Fatalf("GetBotGroupPermsCache = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestBotGroupPermsCache_MissReportsNotFound(t *testing.T) {
	s := realBotPermsCacheTestRedis(t)
	ctx := context.Background()
	groupID := time.Now().UnixNano()

	got, found, err := s.GetBotGroupPermsCache(ctx, groupID)
	if err != nil {
		t.Fatalf("GetBotGroupPermsCache on unknown group: %v", err)
	}
	if found {
		t.Errorf("expected found=false for a group never written, got %+v", got)
	}
}

func TestBotGroupPermsCache_ExpiresAfterTTL(t *testing.T) {
	s := realBotPermsCacheTestRedis(t)
	ctx := context.Background()
	groupID := time.Now().UnixNano()

	// setWithTTLScript's EX floor is whole seconds (matches every other
	// TTL-expiry test against a real Redis in this package, e.g.
	// antibetrayal_test.go/selfinflictedrestrict_test.go) — a sub-second
	// TTL like the cache's own 1.5s production default would round down to
	// EX 1 via int(ttl.Seconds()), but an even shorter one here would hit
	// Redis's own "invalid expire time" floor of 1 second.
	perms := []pgstore.BotGroupPermission{{BotID: 1, GroupID: groupID}}
	if err := s.SetBotGroupPermsCache(ctx, groupID, perms, time.Second); err != nil {
		t.Fatalf("SetBotGroupPermsCache: %v", err)
	}
	time.Sleep(1200 * time.Millisecond)

	_, found, err := s.GetBotGroupPermsCache(ctx, groupID)
	if err != nil {
		t.Fatalf("GetBotGroupPermsCache after expiry: %v", err)
	}
	if found {
		t.Error("expected found=false after the TTL elapsed")
	}
}

func TestBotGroupPermsCache_EmptySliceRoundTrips(t *testing.T) {
	s := realBotPermsCacheTestRedis(t)
	ctx := context.Background()
	groupID := time.Now().UnixNano()

	if err := s.SetBotGroupPermsCache(ctx, groupID, nil, time.Minute); err != nil {
		t.Fatalf("SetBotGroupPermsCache with nil slice: %v", err)
	}
	got, found, err := s.GetBotGroupPermsCache(ctx, groupID)
	if err != nil {
		t.Fatalf("GetBotGroupPermsCache: %v", err)
	}
	if !found {
		t.Fatal("expected found=true — a group with zero registered bots is still a cached, valid answer")
	}
	if len(got) != 0 {
		t.Errorf("got %+v, want empty", got)
	}
}
