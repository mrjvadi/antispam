package redisstore

import (
	"context"
	"testing"
	"time"
)

// TestVerifiedCache_RoundTripAndMiss pins the basic cache-aside contract:
// a Set makes the next Get a hit, and a never-cached user reports a clean
// miss.
func TestVerifiedCache_RoundTripAndMiss(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	userID := time.Now().UnixNano()

	if _, found, err := s.GetVerifiedCache(ctx, userID); err != nil {
		t.Fatalf("GetVerifiedCache (before any set): %v", err)
	} else if found {
		t.Fatal("expected found=false for a never-cached user")
	}

	if err := s.SetVerifiedCache(ctx, userID, true, time.Minute); err != nil {
		t.Fatalf("SetVerifiedCache: %v", err)
	}
	verified, found, err := s.GetVerifiedCache(ctx, userID)
	if err != nil {
		t.Fatalf("GetVerifiedCache (after set true): %v", err)
	}
	if !found || !verified {
		t.Fatalf("expected found=true verified=true after set; got found=%v verified=%v", found, verified)
	}

	notVerifiedID := userID + 1
	if err := s.SetVerifiedCache(ctx, notVerifiedID, false, time.Minute); err != nil {
		t.Fatalf("SetVerifiedCache(false): %v", err)
	}
	verified, found, err = s.GetVerifiedCache(ctx, notVerifiedID)
	if err != nil {
		t.Fatalf("GetVerifiedCache (after set false): %v", err)
	}
	if !found || verified {
		t.Fatalf("expected found=true verified=false after set(false); got found=%v verified=%v", found, verified)
	}
}

// TestVerifiedCache_TTLExpiryReFetches proves a short TTL actually
// expires, so a lost invalidation call self-heals within
// verifiedCacheTTL rather than pinning a stale answer forever.
func TestVerifiedCache_TTLExpiryReFetches(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	userID := time.Now().UnixNano() + 2

	if _, err := setWithTTLScript.Run(ctx, s.rdb, []string{verifiedCacheKey(userID)}, "1", 1).Result(); err != nil {
		t.Fatalf("seeding a short-TTL verified value: %v", err)
	}
	if _, found, err := s.GetVerifiedCache(ctx, userID); err != nil {
		t.Fatalf("GetVerifiedCache (before expiry): %v", err)
	} else if !found {
		t.Fatal("expected found=true immediately after set, before the TTL elapses")
	}

	time.Sleep(1200 * time.Millisecond)

	if _, found, err := s.GetVerifiedCache(ctx, userID); err != nil {
		t.Fatalf("GetVerifiedCache (after expiry): %v", err)
	} else if found {
		t.Fatal("expected found=false after the TTL elapsed — the cache did not actually expire the entry")
	}
}

// TestVerifiedCache_ClearInvalidatesImmediately covers the
// write-invalidation half: MarkVerified's two call sites (captcha.go,
// joinrequest.go) and RevokeVerification's call site (cmdhandler's
// /unverify) all call ClearVerifiedCache instead of waiting out
// verifiedCacheTTL, so a freshly (un)verified user is never served a
// stale cached verdict for the rest of the TTL window.
func TestVerifiedCache_ClearInvalidatesImmediately(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	userID := time.Now().UnixNano() + 3

	if err := s.SetVerifiedCache(ctx, userID, true, time.Minute); err != nil {
		t.Fatalf("SetVerifiedCache: %v", err)
	}
	if err := s.ClearVerifiedCache(ctx, userID); err != nil {
		t.Fatalf("ClearVerifiedCache: %v", err)
	}
	if _, found, err := s.GetVerifiedCache(ctx, userID); err != nil {
		t.Fatalf("GetVerifiedCache (after clear): %v", err)
	} else if found {
		t.Fatal("expected found=false immediately after ClearVerifiedCache, well within the original TTL window")
	}
}
