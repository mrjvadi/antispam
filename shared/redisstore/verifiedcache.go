package redisstore

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// verifiedcache.go caches pgstore.IsVerified for events-manager's
// isGloballyVerified (eventsmanager/emergency.go), which backs
// Settings.SkipVerifiedUsers (plan 008 §9.2). Investigated 2026-09-08
// (Bucket A follow-up) because the earlier audit could not pin down its
// call frequency from static reading alone: isGloballyVerified is called
// from handleJoin (manager.go, every plain group join) and
// handleJoinRequestMsg (joinrequest.go, every chat_join_request), each
// time CaptchaEnabled && SkipVerifiedUsers are both on for the group — a
// genuine join-hot path, one Postgres round trip per new member showing up
// anywhere captcha+skip-verified is configured, not a command-only check.
//
// A verification record itself changes rarely — only through MarkVerified
// (passing a captcha) or RevokeVerification (/unverify) — so
// verifiedCacheTTL is sized the same way fleetaccountcache.go's own
// fleetAccountCacheTTL reasons through its TTL: long enough to meaningfully
// cut Postgres load from a burst of joins (a raid is exactly a burst of
// joins), short enough that nobody has to think about it. 90 seconds
// matches fleetAccountCacheTTL exactly, and is backed up here by real
// write-side invalidation (unlike the fleet-account cache, which
// deliberately skips it) since MarkVerified/RevokeVerification's call
// sites are both already inside services that hold a *Store.
const verifiedCacheTTL = 90 * time.Second

func verifiedCacheKey(userID int64) string {
	return fmt.Sprintf("verified:%d", userID)
}

// GetVerifiedCache returns the cached IsVerified result for a user
// (found=false, no error, on a cache miss).
func (s *Store) GetVerifiedCache(ctx context.Context, userID int64) (verified bool, found bool, err error) {
	v, err := getScript.Run(ctx, s.rdb, []string{verifiedCacheKey(userID)}).Text()
	if err == redis.Nil {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return v == "1", true, nil
}

// SetVerifiedCache populates the cache for a user with a fresh
// verifiedCacheTTL window.
func (s *Store) SetVerifiedCache(ctx context.Context, userID int64, verified bool, ttl time.Duration) error {
	v := "0"
	if verified {
		v = "1"
	}
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{verifiedCacheKey(userID)}, v, int(ttl.Seconds())).Result()
	return err
}

// ClearVerifiedCache invalidates the cached result for a user —
// write-invalidation for both pgstore.MarkVerified (captcha.go's and
// joinrequest.go's own captcha-pass handlers) and pgstore.RevokeVerification
// (cmdhandler/emergency.go's /unverify), so the very next
// GetVerifiedCache call sees the new state rather than serving a stale
// answer for up to verifiedCacheTTL. Deleting the key rather than writing
// the new known value follows this package's own ClearBlacklistCache
// convention: the next Get simply misses and falls through to a fresh
// pgstore.IsVerified read.
func (s *Store) ClearVerifiedCache(ctx context.Context, userID int64) error {
	_, err := delScript.Run(ctx, s.rdb, []string{verifiedCacheKey(userID)}).Result()
	return err
}
