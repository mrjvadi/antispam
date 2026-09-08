package redisstore

import (
	"context"
	"testing"
	"time"
)

// TestUserbotAccountsCache_RoundTripAndMiss pins the basic cache-aside
// contract message-analyzer's refreshUserbotAccounts relies on to skip a
// Postgres round trip when another replica already published a fresh
// snapshot.
func TestUserbotAccountsCache_RoundTripAndMiss(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()

	// One well-known key for this cache — clear leftover state from a
	// previous run in the same Redis instance by waiting out any TTL is
	// impractical, so instead just overwrite it below; the miss assertion
	// only needs a fresh key, which the TTL-expiry test provides.
	want := []int64{100, 200, 300}
	if err := s.SetUserbotAccountsCache(ctx, want, time.Minute); err != nil {
		t.Fatalf("SetUserbotAccountsCache: %v", err)
	}
	got, found, err := s.GetUserbotAccountsCache(ctx)
	if err != nil {
		t.Fatalf("GetUserbotAccountsCache (after set): %v", err)
	}
	if !found {
		t.Fatal("expected found=true after SetUserbotAccountsCache")
	}
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, got)
		}
	}

	// An empty set (no userbot accounts registered) is a real, meaningful
	// answer, not "nothing cached yet".
	if err := s.SetUserbotAccountsCache(ctx, nil, time.Minute); err != nil {
		t.Fatalf("SetUserbotAccountsCache(nil): %v", err)
	}
	got, found, err = s.GetUserbotAccountsCache(ctx)
	if err != nil {
		t.Fatalf("GetUserbotAccountsCache (after set nil): %v", err)
	}
	if !found {
		t.Fatal("expected found=true after SetUserbotAccountsCache(nil)")
	}
	if len(got) != 0 {
		t.Fatalf("expected an empty id list, got %v", got)
	}
}

// TestUserbotAccountsCache_TTLExpiryReFetches proves the TTL actually
// expires — this cache has no explicit invalidation (no "flip" event to
// invalidate on, only a periodic refresh), so the TTL is the only
// freshness mechanism and must genuinely work.
func TestUserbotAccountsCache_TTLExpiryReFetches(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()

	if err := s.SetUserbotAccountsCache(ctx, []int64{1, 2, 3}, time.Second); err != nil {
		t.Fatalf("SetUserbotAccountsCache: %v", err)
	}
	if _, found, err := s.GetUserbotAccountsCache(ctx); err != nil {
		t.Fatalf("GetUserbotAccountsCache (before expiry): %v", err)
	} else if !found {
		t.Fatal("expected found=true immediately after set, before the TTL elapses")
	}

	time.Sleep(1200 * time.Millisecond)

	if _, found, err := s.GetUserbotAccountsCache(ctx); err != nil {
		t.Fatalf("GetUserbotAccountsCache (after expiry): %v", err)
	} else if found {
		t.Fatal("expected found=false after the TTL elapsed — the cache did not actually expire the entry")
	}
}
