package redisstore

import (
	"context"
	"testing"
	"time"
)

// TestTabchiStatusCache_RoundTripAndMiss pins the basic cache-aside
// contract: a Set makes the next Get a hit (what lets a real caller skip
// its Postgres round trip), and an unset user is reported as a clean miss
// rather than an empty-string false positive.
func TestTabchiStatusCache_RoundTripAndMiss(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	userID := time.Now().UnixNano()

	if _, found, err := s.GetTabchiStatusCache(ctx, userID); err != nil {
		t.Fatalf("GetTabchiStatusCache (before any set): %v", err)
	} else if found {
		t.Fatal("expected found=false for a never-cached user")
	}

	if err := s.SetTabchiStatusCache(ctx, userID, "confirmed", time.Minute); err != nil {
		t.Fatalf("SetTabchiStatusCache: %v", err)
	}
	status, found, err := s.GetTabchiStatusCache(ctx, userID)
	if err != nil {
		t.Fatalf("GetTabchiStatusCache (after set): %v", err)
	}
	if !found || status != "confirmed" {
		t.Fatalf("expected found=true status=confirmed after set; got found=%v status=%q", found, status)
	}
}

// TestTabchiStatusCache_EmptyStatusIsARealCachedValue covers the one
// wrinkle this cache has that GetBlacklistCache doesn't: "" (never
// flagged) is a legitimate, cacheable answer, not indistinguishable from
// "nothing cached yet" — only the found bool tells the two apart.
func TestTabchiStatusCache_EmptyStatusIsARealCachedValue(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	userID := time.Now().UnixNano() + 1

	if err := s.SetTabchiStatusCache(ctx, userID, "", time.Minute); err != nil {
		t.Fatalf("SetTabchiStatusCache(\"\"): %v", err)
	}
	status, found, err := s.GetTabchiStatusCache(ctx, userID)
	if err != nil {
		t.Fatalf("GetTabchiStatusCache: %v", err)
	}
	if !found {
		t.Fatal("expected found=true for a cached empty status — an empty string is a real answer here, not a miss")
	}
	if status != "" {
		t.Fatalf("expected status=%q, got %q", "", status)
	}
}

// TestTabchiStatusCache_TTLExpiryReFetches proves a short TTL actually
// expires: a value set with a sub-second TTL must read back as a miss
// once that window has passed, so a caller falls through to a fresh
// pgstore.TabchiStatus read rather than serving a stale verdict forever.
func TestTabchiStatusCache_TTLExpiryReFetches(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	userID := time.Now().UnixNano() + 2

	// setWithTTLScript (what SetTabchiStatusCache itself calls) takes its
	// TTL in whole seconds, so a sub-second TTL can't be expressed through
	// SetTabchiStatusCache's own time.Duration parameter — seed the key
	// directly with the shortest expressible TTL (1s) instead, matching
	// systemflagcache_test.go/panelstatscache_test.go's identical
	// workaround for the same underlying constraint.
	if _, err := setWithTTLScript.Run(ctx, s.rdb, []string{tabchiStatusKey(userID)}, "watching", 1).Result(); err != nil {
		t.Fatalf("seeding a short-TTL tabchi status value: %v", err)
	}
	if _, found, err := s.GetTabchiStatusCache(ctx, userID); err != nil {
		t.Fatalf("GetTabchiStatusCache (before expiry): %v", err)
	} else if !found {
		t.Fatal("expected found=true immediately after set, before the TTL elapses")
	}

	time.Sleep(1200 * time.Millisecond)

	if _, found, err := s.GetTabchiStatusCache(ctx, userID); err != nil {
		t.Fatalf("GetTabchiStatusCache (after expiry): %v", err)
	} else if found {
		t.Fatal("expected found=false after the TTL elapsed — the cache did not actually expire the entry")
	}
}

// TestTabchiStatusCache_ClearInvalidatesImmediately covers the
// write-invalidation half: SetTabchiStatus/RecordTabchiEvidence's
// auto-confirm transition both call ClearTabchiStatusCache instead of
// waiting out tabchiStatusCacheTTL, so a freshly-confirmed (or
// freshly-cleared) user is never served a stale cached verdict for the
// rest of the TTL window.
func TestTabchiStatusCache_ClearInvalidatesImmediately(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	userID := time.Now().UnixNano() + 3

	if err := s.SetTabchiStatusCache(ctx, userID, "watching", time.Minute); err != nil {
		t.Fatalf("SetTabchiStatusCache: %v", err)
	}
	if err := s.ClearTabchiStatusCache(ctx, userID); err != nil {
		t.Fatalf("ClearTabchiStatusCache: %v", err)
	}
	if _, found, err := s.GetTabchiStatusCache(ctx, userID); err != nil {
		t.Fatalf("GetTabchiStatusCache (after clear): %v", err)
	} else if found {
		t.Fatal("expected found=false immediately after ClearTabchiStatusCache, well within the original TTL window")
	}
}
