package redisstore

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestPanelStatCache_RoundTripAndMiss pins the basic cache-aside contract
// every command-handler panel-stat wrapper relies on to skip its Postgres
// aggregate query on a hit.
func TestPanelStatCache_RoundTripAndMiss(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	name := fmt.Sprintf("test:pending_review:%d", time.Now().UnixNano())

	if _, found, err := s.GetPanelStatCache(ctx, name); err != nil {
		t.Fatalf("GetPanelStatCache (before any set): %v", err)
	} else if found {
		t.Fatal("expected found=false for a never-cached stat")
	}

	if err := s.SetPanelStatCache(ctx, name, []byte("42")); err != nil {
		t.Fatalf("SetPanelStatCache: %v", err)
	}
	raw, found, err := s.GetPanelStatCache(ctx, name)
	if err != nil {
		t.Fatalf("GetPanelStatCache (after set): %v", err)
	}
	if !found || string(raw) != "42" {
		t.Fatalf("expected found=true raw=%q after set; got found=%v raw=%q", "42", found, raw)
	}
}

// TestPanelStatCache_TTLExpiryReFetches proves the short TTL actually
// expires so a stale display number is only ever stale for
// panelStatCacheTTL, never longer — the codebase's own convention for a
// no-invalidation, expire-and-refetch cache (no write-side test needed
// here: these stats are accepted as staleness-tolerant, per the audit
// that added them, unlike TabchiStatus/the global automation flag).
func TestPanelStatCache_TTLExpiryReFetches(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	name := fmt.Sprintf("test:pending_review:%d", time.Now().UnixNano()+1)

	if _, err := setWithTTLScript.Run(ctx, s.rdb, []string{panelStatCacheKey(name)}, "7", 1).Result(); err != nil {
		t.Fatalf("seeding a short-TTL stat value: %v", err)
	}
	if _, found, err := s.GetPanelStatCache(ctx, name); err != nil {
		t.Fatalf("GetPanelStatCache (before expiry): %v", err)
	} else if !found {
		t.Fatal("expected found=true immediately after set, before the TTL elapses")
	}

	time.Sleep(1200 * time.Millisecond)

	if _, found, err := s.GetPanelStatCache(ctx, name); err != nil {
		t.Fatalf("GetPanelStatCache (after expiry): %v", err)
	} else if found {
		t.Fatal("expected found=false after the TTL elapsed — the cache did not actually expire the entry")
	}
}
