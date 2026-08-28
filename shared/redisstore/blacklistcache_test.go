package redisstore

import (
	"context"
	"testing"
	"time"
)

// TestClearBlacklistCache covers the 2026-08-28 write-invalidation fix:
// AddToBlacklist/RemoveFromBlacklist (pgstore) now both have a matching
// Redis cache-invalidation call (cmdhandler's handleGlobalBanCommand/
// handleGlobalUnbanCommand, action-worker's executeGlobalBan) instead of
// leaving a stale cached answer to expire on its own over
// blacklistCacheTTL (30 minutes). This pins the Redis half: a cached value
// (either true or false) must be gone — reported as "not found" by
// GetBlacklistCache — immediately after ClearBlacklistCache, not just
// after its TTL elapses.
func TestClearBlacklistCache(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	// Unique per run so repeated executions never collide on a leftover
	// key from a previous run.
	userID := time.Now().UnixNano()

	t.Run("clearing a cached true result", func(t *testing.T) {
		if err := s.SetBlacklistCache(ctx, userID, true, time.Minute); err != nil {
			t.Fatalf("SetBlacklistCache: %v", err)
		}
		banned, found, err := s.GetBlacklistCache(ctx, userID)
		if err != nil {
			t.Fatalf("GetBlacklistCache (before clear): %v", err)
		}
		if !found || !banned {
			t.Fatalf("expected found=true, banned=true before clear; got found=%v banned=%v", found, banned)
		}

		if err := s.ClearBlacklistCache(ctx, userID); err != nil {
			t.Fatalf("ClearBlacklistCache: %v", err)
		}

		_, found, err = s.GetBlacklistCache(ctx, userID)
		if err != nil {
			t.Fatalf("GetBlacklistCache (after clear): %v", err)
		}
		if found {
			t.Fatal("expected found=false immediately after ClearBlacklistCache, cached value was not actually removed")
		}
	})

	t.Run("clearing a cached false result", func(t *testing.T) {
		notBannedID := userID + 1
		if err := s.SetBlacklistCache(ctx, notBannedID, false, time.Minute); err != nil {
			t.Fatalf("SetBlacklistCache: %v", err)
		}
		if err := s.ClearBlacklistCache(ctx, notBannedID); err != nil {
			t.Fatalf("ClearBlacklistCache: %v", err)
		}
		_, found, err := s.GetBlacklistCache(ctx, notBannedID)
		if err != nil {
			t.Fatalf("GetBlacklistCache (after clear): %v", err)
		}
		if found {
			t.Fatal("expected found=false after clearing a cached false result too")
		}
	})

	t.Run("clearing a never-cached user is a safe no-op", func(t *testing.T) {
		neverCachedID := userID + 2
		if err := s.ClearBlacklistCache(ctx, neverCachedID); err != nil {
			t.Fatalf("ClearBlacklistCache on a never-cached key must not error: %v", err)
		}
	})
}
