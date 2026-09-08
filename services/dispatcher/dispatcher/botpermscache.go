package dispatcher

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// botpermscache.go implements plan 091 phase 3 item 3: isRegisteredBot
// (publish.go) previously had no cache at all, unlike every other
// per-message Postgres-backed check on the same hot path (isBlacklisted,
// groupSettings) — under the worker pool phases 1-2 introduced, a burst of
// guest-bot messages in one group became N *simultaneous* uncached
// GetBotGroupPermissions calls instead of N sequential ones. This is a
// short-TTL cache in front of pgstore.GetBotGroupPermissions, keyed by
// group_id (a group's whole permission list, not one per bot_id —
// isRegisteredBot's own linear scan over that list is unaffected). It does
// not modify GetBotGroupPermissions itself.
//
// Redis-backed as of 2026-09-07 (was an in-process map guarded by a
// sync.Mutex, flagged as a cross-instance-state violation — this fleet runs
// multiple horizontally-scaled dispatcher instances, and an in-process
// cache means each instance can answer isRegisteredBot differently for up
// to one TTL window after a bot registration change, plus each instance
// pays its own first-miss Postgres round trip instead of sharing one
// fleet-wide warm cache). See shared/redisstore.GetBotGroupPermsCache/
// SetBotGroupPermsCache for the actual storage — this type is now just the
// thin "get-if-cached, else compute-and-set" orchestration in front of
// those two calls, plus the ttl<=0/nil-source disable path.

// defaultBotPermsCacheTTL — bot registrations (which Action Bots are
// permitted in a group) change far less often than group settings do, but
// this is kept in the same short "smooth over one worker-pool burst" range
// rather than something much longer, since isRegisteredBot's own doc
// comment already treats a stale answer as safety-relevant (BlockGuestBot
// enforcement) in a way settings staleness isn't.
const defaultBotPermsCacheTTL = 1500 * time.Millisecond

// botGroupPermsSource is the minimal surface botPermsCache needs from
// Postgres — matches groupsettings.SettingsGetter's own reasoning:
// *pgstore.Store already satisfies this, and a test can inject a fake with
// no real Postgres behind it.
type botGroupPermsSource interface {
	GetBotGroupPermissions(ctx context.Context, groupID int64) ([]pgstore.BotGroupPermission, error)
}

// botGroupPermsCacheStore is the minimal surface botPermsCache needs from
// Redis — satisfied by *redisstore.Store, and by a fake or a real
// (skip-if-unreachable) Redis instance in tests.
type botGroupPermsCacheStore interface {
	GetBotGroupPermsCache(ctx context.Context, groupID int64) ([]pgstore.BotGroupPermission, bool, error)
	SetBotGroupPermsCache(ctx context.Context, groupID int64, perms []pgstore.BotGroupPermission, ttl time.Duration) error
}

// botPermsCache lives here rather than in a shared package since
// isRegisteredBot is this dispatcher package's only caller. ttl<=0 or a nil
// redis disables caching entirely — every get() call passes straight
// through to pgstore.GetBotGroupPermissions, matching pre-cache behavior
// and staying safe for every existing test that never wires a real Redis.
type botPermsCache struct {
	pg    botGroupPermsSource
	redis botGroupPermsCacheStore
	ttl   time.Duration
}

func newBotPermsCache(pg botGroupPermsSource, redis botGroupPermsCacheStore, ttl time.Duration) *botPermsCache {
	return &botPermsCache{pg: pg, redis: redis, ttl: ttl}
}

func (c *botPermsCache) get(ctx context.Context, groupID int64) ([]pgstore.BotGroupPermission, error) {
	if c.ttl <= 0 || c.redis == nil {
		return c.pg.GetBotGroupPermissions(ctx, groupID)
	}

	if perms, found, err := c.redis.GetBotGroupPermsCache(ctx, groupID); err == nil && found {
		return perms, nil
	}

	perms, err := c.pg.GetBotGroupPermissions(ctx, groupID)
	if err != nil {
		// Not cached — isRegisteredBot's own doc comment already treats a
		// lookup failure as fail-open (true), so the next call retrying
		// Postgres directly (rather than pinning this failure for the
		// full ttl) matches that same "never let a hiccup here start
		// deleting a legitimate Action Bot's messages" intent.
		return perms, err
	}

	// Best-effort: a failed cache write just means the next call misses
	// too and re-queries Postgres — never blocks or fails the caller, same
	// "never blocks the caller" philosophy groupsettings.Store.refreshCache
	// already applies to its own Redis write.
	_ = c.redis.SetBotGroupPermsCache(ctx, groupID, perms, c.ttl)

	return perms, nil
}
