package redisstore

import (
	"context"
	"testing"
	"time"
)

// TestGlobalTitleCache_RoundTripAndMiss pins the basic cache-aside
// contract: a Set makes the next Get a hit, and a never-cached user
// reports a clean miss rather than an empty-title false positive.
func TestGlobalTitleCache_RoundTripAndMiss(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	userID := time.Now().UnixNano()

	if _, found, err := s.GetGlobalTitleCache(ctx, userID); err != nil {
		t.Fatalf("GetGlobalTitleCache (before any set): %v", err)
	} else if found {
		t.Fatal("expected found=false for a never-cached user")
	}

	if err := s.SetGlobalTitleCache(ctx, userID, "کاپیتان"); err != nil {
		t.Fatalf("SetGlobalTitleCache: %v", err)
	}
	title, found, err := s.GetGlobalTitleCache(ctx, userID)
	if err != nil {
		t.Fatalf("GetGlobalTitleCache (after set): %v", err)
	}
	if !found || title != "کاپیتان" {
		t.Fatalf("expected found=true title=%q after set; got found=%v title=%q", "کاپیتان", found, title)
	}
}

// TestGlobalTitleCache_EmptyTitleIsARealCachedValue covers the one wrinkle
// this cache has: "" (no global title) is a legitimate, cacheable answer,
// not indistinguishable from "nothing cached yet" — only the found bool
// tells the two apart, same as tabchicache.go's own empty-string case.
func TestGlobalTitleCache_EmptyTitleIsARealCachedValue(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	userID := time.Now().UnixNano() + 1

	if err := s.SetGlobalTitleCache(ctx, userID, ""); err != nil {
		t.Fatalf("SetGlobalTitleCache(\"\"): %v", err)
	}
	title, found, err := s.GetGlobalTitleCache(ctx, userID)
	if err != nil {
		t.Fatalf("GetGlobalTitleCache: %v", err)
	}
	if !found {
		t.Fatal("expected found=true for a cached empty title — an empty string is a real answer here, not a miss")
	}
	if title != "" {
		t.Fatalf("expected title=%q, got %q", "", title)
	}
}

// TestGlobalTitleCache_TTLExpiryReFetches proves a short TTL actually
// expires so a lost invalidation self-heals within globalTitleCacheTTL.
func TestGlobalTitleCache_TTLExpiryReFetches(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	userID := time.Now().UnixNano() + 2

	if _, err := setWithTTLScript.Run(ctx, s.rdb, []string{globalTitleCacheKey(userID)}, "کاپیتان", 1).Result(); err != nil {
		t.Fatalf("seeding a short-TTL title value: %v", err)
	}
	if _, found, err := s.GetGlobalTitleCache(ctx, userID); err != nil {
		t.Fatalf("GetGlobalTitleCache (before expiry): %v", err)
	} else if !found {
		t.Fatal("expected found=true immediately after set, before the TTL elapses")
	}

	time.Sleep(1200 * time.Millisecond)

	if _, found, err := s.GetGlobalTitleCache(ctx, userID); err != nil {
		t.Fatalf("GetGlobalTitleCache (after expiry): %v", err)
	} else if found {
		t.Fatal("expected found=false after the TTL elapsed — the cache did not actually expire the entry")
	}
}

// TestGlobalTitleCache_ClearInvalidatesImmediately covers the
// write-invalidation half: SetGlobalTitle's call site
// (globaladmin.go's /globaltitle) calls ClearGlobalTitleCache right after
// a successful write, so /info and /id show the new title immediately
// instead of a stale one for the rest of globalTitleCacheTTL.
func TestGlobalTitleCache_ClearInvalidatesImmediately(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	userID := time.Now().UnixNano() + 3

	if err := s.SetGlobalTitleCache(ctx, userID, "کاپیتان"); err != nil {
		t.Fatalf("SetGlobalTitleCache: %v", err)
	}
	if err := s.ClearGlobalTitleCache(ctx, userID); err != nil {
		t.Fatalf("ClearGlobalTitleCache: %v", err)
	}
	if _, found, err := s.GetGlobalTitleCache(ctx, userID); err != nil {
		t.Fatalf("GetGlobalTitleCache (after clear): %v", err)
	} else if found {
		t.Fatal("expected found=false immediately after ClearGlobalTitleCache, well within the original TTL window")
	}
}
