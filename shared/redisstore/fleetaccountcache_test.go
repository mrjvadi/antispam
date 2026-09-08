package redisstore

import (
	"context"
	"testing"
	"time"
)

// TestFleetAccountCache_RoundTripAndMiss pins the basic cache-aside
// contract command-handler's target-guard wrapper relies on to skip its
// Postgres round trip on a hit.
func TestFleetAccountCache_RoundTripAndMiss(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	userID := time.Now().UnixNano()

	if _, found, err := s.GetFleetAccountCache(ctx, userID); err != nil {
		t.Fatalf("GetFleetAccountCache (before any set): %v", err)
	} else if found {
		t.Fatal("expected found=false for a never-cached user")
	}

	if err := s.SetFleetAccountCache(ctx, userID, true); err != nil {
		t.Fatalf("SetFleetAccountCache: %v", err)
	}
	isFleet, found, err := s.GetFleetAccountCache(ctx, userID)
	if err != nil {
		t.Fatalf("GetFleetAccountCache (after set true): %v", err)
	}
	if !found || !isFleet {
		t.Fatalf("expected found=true isFleet=true after set; got found=%v isFleet=%v", found, isFleet)
	}

	notFleetID := userID + 1
	if err := s.SetFleetAccountCache(ctx, notFleetID, false); err != nil {
		t.Fatalf("SetFleetAccountCache(false): %v", err)
	}
	isFleet, found, err = s.GetFleetAccountCache(ctx, notFleetID)
	if err != nil {
		t.Fatalf("GetFleetAccountCache (after set false): %v", err)
	}
	if !found || isFleet {
		t.Fatalf("expected found=true isFleet=false after set(false); got found=%v isFleet=%v", found, isFleet)
	}
}

// TestFleetAccountCache_TTLExpiryReFetches proves the TTL actually
// expires — this cache has no write-side invalidation (see
// fleetaccountcache.go's own doc comment for why), so the TTL is the
// ONLY freshness mechanism and must genuinely work.
func TestFleetAccountCache_TTLExpiryReFetches(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	userID := time.Now().UnixNano() + 2

	if _, err := setWithTTLScript.Run(ctx, s.rdb, []string{fleetAccountCacheKey(userID)}, "1", 1).Result(); err != nil {
		t.Fatalf("seeding a short-TTL fleet-account value: %v", err)
	}
	if _, found, err := s.GetFleetAccountCache(ctx, userID); err != nil {
		t.Fatalf("GetFleetAccountCache (before expiry): %v", err)
	} else if !found {
		t.Fatal("expected found=true immediately after set, before the TTL elapses")
	}

	time.Sleep(1200 * time.Millisecond)

	if _, found, err := s.GetFleetAccountCache(ctx, userID); err != nil {
		t.Fatalf("GetFleetAccountCache (after expiry): %v", err)
	} else if found {
		t.Fatal("expected found=false after the TTL elapsed — the cache did not actually expire the entry")
	}
}
