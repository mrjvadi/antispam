package redisstore

import (
	"context"
	"testing"
	"time"
)

// TestGlobalFeaturesCache_RoundTripAndMiss pins the basic cache-aside
// contract shared/features.Store relies on to skip its Mongo round trip
// on a hit.
func TestGlobalFeaturesCache_RoundTripAndMiss(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	// One well-known key for this cache (not per-entity like its
	// cousins), so clear it first to isolate this test from any leftover
	// state a previous run in the same Redis instance left behind.
	if err := s.ClearGlobalFeaturesCache(ctx); err != nil {
		t.Fatalf("ClearGlobalFeaturesCache (setup): %v", err)
	}

	if _, found, err := s.GetGlobalFeaturesCache(ctx); err != nil {
		t.Fatalf("GetGlobalFeaturesCache (before any set): %v", err)
	} else if found {
		t.Fatal("expected found=false right after a clear")
	}

	want := []string{"tabchi", "lottery"}
	if err := s.SetGlobalFeaturesCache(ctx, want); err != nil {
		t.Fatalf("SetGlobalFeaturesCache: %v", err)
	}
	got, found, err := s.GetGlobalFeaturesCache(ctx)
	if err != nil {
		t.Fatalf("GetGlobalFeaturesCache (after set): %v", err)
	}
	if !found {
		t.Fatal("expected found=true after SetGlobalFeaturesCache")
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("expected %v, got %v", want, got)
	}

	// An empty (nothing disabled) set is a real, meaningful answer, not
	// "nothing cached yet" — mirrors tabchicache.go's empty-string case.
	if err := s.SetGlobalFeaturesCache(ctx, nil); err != nil {
		t.Fatalf("SetGlobalFeaturesCache(nil): %v", err)
	}
	got, found, err = s.GetGlobalFeaturesCache(ctx)
	if err != nil {
		t.Fatalf("GetGlobalFeaturesCache (after set nil): %v", err)
	}
	if !found {
		t.Fatal("expected found=true after SetGlobalFeaturesCache(nil) — an empty set is still a cached answer")
	}
	if len(got) != 0 {
		t.Fatalf("expected an empty disabled set, got %v", got)
	}
}

// TestGlobalFeaturesCache_TTLExpiryReFetches proves the safety-net TTL
// actually expires so a lost invalidation (crash between the Mongo write
// and the Redis DEL) self-heals instead of pinning a stale switch state
// forever.
func TestGlobalFeaturesCache_TTLExpiryReFetches(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()

	if _, err := setWithTTLScript.Run(ctx, s.rdb, []string{globalFeaturesCacheKey}, `["tabchi"]`, 1).Result(); err != nil {
		t.Fatalf("seeding a short-TTL disabled-features value: %v", err)
	}
	if _, found, err := s.GetGlobalFeaturesCache(ctx); err != nil {
		t.Fatalf("GetGlobalFeaturesCache (before expiry): %v", err)
	} else if !found {
		t.Fatal("expected found=true immediately after set, before the TTL elapses")
	}

	time.Sleep(1200 * time.Millisecond)

	if _, found, err := s.GetGlobalFeaturesCache(ctx); err != nil {
		t.Fatalf("GetGlobalFeaturesCache (after expiry): %v", err)
	} else if found {
		t.Fatal("expected found=false after the TTL elapsed — the cache did not actually expire the entry")
	}
}

// TestGlobalFeaturesCache_ClearInvalidatesImmediately covers the
// write-invalidation half: Store.SetEnabled calls ClearGlobalFeaturesCache
// right after persisting to Mongo, so every replica's very next read sees
// the change instead of a stale one for up to globalFeaturesCacheTTL.
func TestGlobalFeaturesCache_ClearInvalidatesImmediately(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()

	if err := s.SetGlobalFeaturesCache(ctx, []string{"tabchi"}); err != nil {
		t.Fatalf("SetGlobalFeaturesCache: %v", err)
	}
	if err := s.ClearGlobalFeaturesCache(ctx); err != nil {
		t.Fatalf("ClearGlobalFeaturesCache: %v", err)
	}
	if _, found, err := s.GetGlobalFeaturesCache(ctx); err != nil {
		t.Fatalf("GetGlobalFeaturesCache (after clear): %v", err)
	} else if found {
		t.Fatal("expected found=false immediately after ClearGlobalFeaturesCache, well within the original TTL window")
	}
}
