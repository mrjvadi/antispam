package cmdhandler

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// fleetaccountcache.go adds a Redis cache-aside in front of
// pgstore.IsFleetAccount (== pgstore.IsKnownBot — see that method's own
// doc comment) for this service's moderation-command target guards:
// ban/kick/mute/warn and their global variants all check this on the
// resolved target before publishing an ActionRequest — see this method's
// call sites in commandengine.go (executor.Deps.IsFleetAccount), warn.go,
// globaladmin.go and handler.go's own harmful-moderation-action guard.
//
// Same shape as dispatcher/blacklist.go's isBlacklisted: Redis first, a
// pgstore call on a miss, write-through on that result, fail OPEN (report
// "not a fleet account") on any Redis or Postgres error — this guard's
// existing contract already fails open on a Postgres error (see this
// method's callers' own "fail-open, same as other live lookups" comments),
// so adding a cache in front of it must not change that.
//
// No write-side invalidation: see shared/redisstore's
// fleetAccountCacheTTL doc comment for why (its only real writer,
// UpsertBotRegistry, is called from services/gateway — off limits for
// this change — and services/userbot-pool).
func (h *Handler) isFleetAccountCached(ctx context.Context, userID int64) (bool, error) {
	if h.redis != nil {
		if isFleet, found, err := h.redis.GetFleetAccountCache(ctx, userID); err == nil && found {
			return isFleet, nil
		}
	}
	if h.pg == nil {
		return false, nil
	}
	isFleet, err := h.pg.IsFleetAccount(ctx, userID)
	if err != nil {
		return false, err
	}
	if h.redis != nil {
		if err := h.redis.SetFleetAccountCache(ctx, userID, isFleet); err != nil {
			h.log.Debug("fleet account cache write failed", logger.Error(err), logger.Int64("user_id", userID))
		}
	}
	return isFleet, nil
}
