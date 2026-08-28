package dispatcher

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// blacklist.go closes a real gap found live 2026-08-28 (user report,
// same investigation as globalban.go's rewrite in action-worker): a
// user already sitting in a group BEFORE they get globally banned never
// gets checked again until they happen to leave and rejoin — the only
// existing enforcement point was events-manager's own isBlacklisted call
// inside handleJoin. A member who was already present, or who slips in
// before their ban's per-group ActionBan fan-out (see
// actionworker.executeGlobalBan) has actually reached their group, could
// keep posting indefinitely. This adds the same check at message time.

// blacklistCacheTTL mirrors events-manager's own constant of the same
// name (manager.go) exactly — both services cache the identical fact
// (pgstore.IsBlacklisted for a user_id) through the identical shared
// redisstore key, so they must agree on freshness or one service could
// keep enforcing a stale answer past the other's cache invalidation.
const blacklistCacheTTL = 30 * time.Minute

// isBlacklisted wraps pgstore.IsBlacklisted with the exact Redis
// cache-aside layer events-manager's own isBlacklisted (manager.go)
// already established — reusing the same shared/redisstore primitives
// (GetBlacklistCache/SetBlacklistCache) rather than duplicating the
// caching logic a second time. A cache hit costs one Redis round trip; a
// miss costs one Postgres round trip and then warms the cache for the
// next 30 minutes, so the overwhelmingly common case (a warm cache, not
// blacklisted) stays cheap on this hot per-message path.
func (d *Dispatcher) isBlacklisted(ctx context.Context, userID int64) (bool, error) {
	if d.redis != nil {
		if cached, found, err := d.redis.GetBlacklistCache(ctx, userID); err == nil && found {
			return cached, nil
		}
	}
	if d.pg == nil {
		return false, nil
	}
	banned, err := d.pg.IsBlacklisted(ctx, userID)
	if err != nil {
		return false, err
	}
	if d.redis != nil {
		if err := d.redis.SetBlacklistCache(ctx, userID, banned, blacklistCacheTTL); err != nil {
			d.log.Warn("set blacklist cache failed", logger.Error(err), logger.Int64("user_id", userID))
		}
	}
	return banned, nil
}
