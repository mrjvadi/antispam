package redisstore

import (
	"context"
	"testing"
	"time"
)

// TestRecentAutomatedActionCache_RoundTripAndMiss pins the basic
// cache-aside contract: a Set makes the next Get a hit, and a never-cached
// (group, user) pair reports a clean miss.
func TestRecentAutomatedActionCache_RoundTripAndMiss(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	groupID := time.Now().UnixNano()
	userID := groupID + 1

	if _, found, err := s.GetRecentAutomatedActionCache(ctx, groupID, userID); err != nil {
		t.Fatalf("GetRecentAutomatedActionCache (before any set): %v", err)
	} else if found {
		t.Fatal("expected found=false for a never-cached pair")
	}

	if err := s.SetRecentAutomatedActionCache(ctx, groupID, userID, true, time.Minute); err != nil {
		t.Fatalf("SetRecentAutomatedActionCache: %v", err)
	}
	exists, found, err := s.GetRecentAutomatedActionCache(ctx, groupID, userID)
	if err != nil {
		t.Fatalf("GetRecentAutomatedActionCache (after set true): %v", err)
	}
	if !found || !exists {
		t.Fatalf("expected found=true exists=true after set; got found=%v exists=%v", found, exists)
	}

	notRecentUserID := userID + 1
	if err := s.SetRecentAutomatedActionCache(ctx, groupID, notRecentUserID, false, time.Minute); err != nil {
		t.Fatalf("SetRecentAutomatedActionCache(false): %v", err)
	}
	exists, found, err = s.GetRecentAutomatedActionCache(ctx, groupID, notRecentUserID)
	if err != nil {
		t.Fatalf("GetRecentAutomatedActionCache (after set false): %v", err)
	}
	if !found || exists {
		t.Fatalf("expected found=true exists=false after set(false); got found=%v exists=%v", found, exists)
	}
}

// TestRecentAutomatedActionCache_TTLExpiryReFetches proves the TTL
// actually expires — this cache has no write-side invalidation (see
// recentactioncache.go's own doc comment for why), so the TTL is the ONLY
// freshness mechanism and must genuinely work.
func TestRecentAutomatedActionCache_TTLExpiryReFetches(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	groupID := time.Now().UnixNano() + 2
	userID := groupID + 1

	if _, err := setWithTTLScript.Run(ctx, s.rdb, []string{recentAutomatedActionCacheKey(groupID, userID)}, "1", 1).Result(); err != nil {
		t.Fatalf("seeding a short-TTL recent-action value: %v", err)
	}
	if _, found, err := s.GetRecentAutomatedActionCache(ctx, groupID, userID); err != nil {
		t.Fatalf("GetRecentAutomatedActionCache (before expiry): %v", err)
	} else if !found {
		t.Fatal("expected found=true immediately after set, before the TTL elapses")
	}

	time.Sleep(1200 * time.Millisecond)

	if _, found, err := s.GetRecentAutomatedActionCache(ctx, groupID, userID); err != nil {
		t.Fatalf("GetRecentAutomatedActionCache (after expiry): %v", err)
	} else if found {
		t.Fatal("expected found=false after the TTL elapsed — the cache did not actually expire the entry")
	}
}
