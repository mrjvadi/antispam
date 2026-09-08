package redisstore

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// fleetaccountcache.go caches pgstore.IsKnownBot/IsFleetAccount (the same
// underlying `bots` table EXISTS query — IsFleetAccount just delegates to
// IsKnownBot, see fleetaccounts.go's own doc comment) for command-handler's
// moderation-command target guards: ban/kick/mute/warn and their global
// variants all check this on the resolved target before publishing an
// ActionRequest, so this runs on every single one of those commands.
//
// fleetAccountCacheTTL is deliberately longer than this package's other,
// security-relevant caches (tabchicache.go's 10s, systemflagcache.go's
// 30s): the `bots` table changes only when an operator explicitly adds or
// removes a fleet account (services/gateway's botmanager.go,
// services/userbot-pool's service.go, both calling
// pgstore.UpsertBotRegistry) — a rare, deliberate, human-driven event, not
// something that needs to propagate in seconds. No write-side
// invalidation is wired to UpsertBotRegistry: its only real callers live
// in services/gateway (off limits for this change) and
// services/userbot-pool, and going through either to add an invalidation
// hook would reach further than this cache-aside addition should. Plain
// TTL expiry is the accepted tradeoff instead, same shape as this
// package's already-existing GetBotGroupPermsCache above. The practical
// exposure is small either direction: a freshly-added fleet account could
// still be moderated for up to the TTL (harmless — nothing about
// registering a fleet account time-pressures banning it a moment later),
// and a freshly-removed one stays protected for up to the TTL (an operator
// who just demoted an account and wants it banned immediately can simply
// wait out one TTL window, an acceptable ask for a rare admin action).
// 90 seconds is long enough to meaningfully cut Postgres load from a burst
// of moderation commands while staying well short of "an operator has to
// remember this happened."
const fleetAccountCacheTTL = 90 * time.Second

func fleetAccountCacheKey(userID int64) string {
	return fmt.Sprintf("fleetaccount:%d", userID)
}

// GetFleetAccountCache returns the cached fleet-account result for a user
// (found=false, no error, on a cache miss).
func (s *Store) GetFleetAccountCache(ctx context.Context, userID int64) (isFleet bool, found bool, err error) {
	v, err := getScript.Run(ctx, s.rdb, []string{fleetAccountCacheKey(userID)}).Text()
	if err == redis.Nil {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return v == "1", true, nil
}

// SetFleetAccountCache populates the cache for a user with a fresh
// fleetAccountCacheTTL window.
func (s *Store) SetFleetAccountCache(ctx context.Context, userID int64, isFleet bool) error {
	v := "0"
	if isFleet {
		v = "1"
	}
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{fleetAccountCacheKey(userID)}, v, int(fleetAccountCacheTTL.Seconds())).Result()
	return err
}
