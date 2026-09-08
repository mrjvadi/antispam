package redisstore

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestSystemFlagCache_RoundTripAndMiss pins the basic cache-aside contract
// a caller relies on to skip its Postgres round trip on a hit.
func TestSystemFlagCache_RoundTripAndMiss(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	key := fmt.Sprintf("test:global_automation_pause:%d", time.Now().UnixNano())

	if _, found, err := s.GetSystemFlagCache(ctx, key); err != nil {
		t.Fatalf("GetSystemFlagCache (before any set): %v", err)
	} else if found {
		t.Fatal("expected found=false for a never-cached flag")
	}

	if err := s.SetSystemFlagCache(ctx, key, true); err != nil {
		t.Fatalf("SetSystemFlagCache: %v", err)
	}
	value, found, err := s.GetSystemFlagCache(ctx, key)
	if err != nil {
		t.Fatalf("GetSystemFlagCache (after set true): %v", err)
	}
	if !found || !value {
		t.Fatalf("expected found=true value=true after set; got found=%v value=%v", found, value)
	}

	if err := s.SetSystemFlagCache(ctx, key, false); err != nil {
		t.Fatalf("SetSystemFlagCache(false): %v", err)
	}
	value, found, err = s.GetSystemFlagCache(ctx, key)
	if err != nil {
		t.Fatalf("GetSystemFlagCache (after set false): %v", err)
	}
	if !found || value {
		t.Fatalf("expected found=true value=false after set(false); got found=%v value=%v", found, value)
	}
}

// TestSystemFlagCache_TTLExpiryReFetches proves the safety-net TTL
// actually expires so a lost invalidation self-heals instead of pinning a
// stale value forever. Exercised directly against the Redis key rather
// than through systemFlagCacheTTL (30s, too slow for a unit test) by
// writing with the raw setWithTTLScript this file's own SetSystemFlagCache
// uses internally.
func TestSystemFlagCache_TTLExpiryReFetches(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	key := fmt.Sprintf("test:global_automation_pause:%d", time.Now().UnixNano()+1)

	if _, err := setWithTTLScript.Run(ctx, s.rdb, []string{systemFlagCacheKey(key)}, "1", 1).Result(); err != nil {
		t.Fatalf("seeding a short-TTL flag value: %v", err)
	}
	if _, found, err := s.GetSystemFlagCache(ctx, key); err != nil {
		t.Fatalf("GetSystemFlagCache (before expiry): %v", err)
	} else if !found {
		t.Fatal("expected found=true immediately after set, before the TTL elapses")
	}

	time.Sleep(1200 * time.Millisecond)

	if _, found, err := s.GetSystemFlagCache(ctx, key); err != nil {
		t.Fatalf("GetSystemFlagCache (after expiry): %v", err)
	} else if found {
		t.Fatal("expected found=false after the TTL elapsed — the cache did not actually expire the entry")
	}
}

// TestSystemFlagCache_ClearInvalidatesImmediately covers the
// write-invalidation half: cmdhandler's /globalpause and /globalresume
// both call ClearSystemFlagCache right after pgstore.SetSystemFlag, so
// action-worker's very next read across the whole fleet sees the new
// value instead of a stale one for up to systemFlagCacheTTL.
func TestSystemFlagCache_ClearInvalidatesImmediately(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	key := fmt.Sprintf("test:global_automation_pause:%d", time.Now().UnixNano()+2)

	if err := s.SetSystemFlagCache(ctx, key, true); err != nil {
		t.Fatalf("SetSystemFlagCache: %v", err)
	}
	if err := s.ClearSystemFlagCache(ctx, key); err != nil {
		t.Fatalf("ClearSystemFlagCache: %v", err)
	}
	if _, found, err := s.GetSystemFlagCache(ctx, key); err != nil {
		t.Fatalf("GetSystemFlagCache (after clear): %v", err)
	} else if found {
		t.Fatal("expected found=false immediately after ClearSystemFlagCache, well within the original TTL window")
	}
}
