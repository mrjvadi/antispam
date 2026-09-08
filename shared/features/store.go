package features

import (
	"context"
	"sync"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// cacheTTL bounds how stale a switch can be for a replica that, for
// whatever reason, misses the Redis cache (a cold local process, a
// transient Redis error) and falls back to Mongo. The set changes almost
// never — an operator flips one every few weeks at most — while
// IsEnabled is consulted on essentially every command, so both a local
// fallback fetch and the shared Redis cache-aside in front of Mongo use
// this same short window.
//
// Previously this was an in-process sync.RWMutex + map[ID]struct{}
// cache, deliberately not a Redis cache "like groupsettings" (see this
// file's git history) on the theory that one tiny fleet-wide list
// converging independently per replica was simpler than a shared
// invalidation protocol. Under this project's standing
// no-in-process-cross-instance-state rule that no longer holds: a
// fleet-wide kill-switch flip took up to cacheTTL to converge PER
// REPLICA independently (each re-polling Mongo on its own schedule), not
// fleet-wide at once. Store now mirrors the TabchiStatus/GetSystemFlag
// cache-aside pattern (shared/redisstore/{tabchicache,systemflagcache}.go):
// a shared Redis key with write-through invalidation on SetEnabled, so
// every replica's very next read sees a flip immediately instead of
// riding out this TTL — which now only guards the redis-unavailable
// fallback path and a lost invalidation.
const cacheTTL = 15 * time.Second

// Store answers "is this capability switched on" and is safe for
// concurrent use.
type Store struct {
	mongo *mongostore.Store
	redis *redisstore.Store
	log   *logger.Logger

	// mu/disabled/fetchedAt back the local in-memory fallback used when
	// redis is nil (unit tests, or a caller built without one) or a Redis
	// round trip itself fails — the same fail-safe posture IsEnabled's
	// own doc comment already commits to, now one layer further out.
	mu        sync.RWMutex
	disabled  map[ID]struct{}
	fetchedAt time.Time
}

// NewStore builds a Store with no Redis cache — every read falls back to
// the local in-process cache in front of Mongo. Kept for callers/tests
// that only have a Mongo handle; production wiring should prefer
// NewStoreWithRedis (see shared/bootstrap).
func NewStore(mongo *mongostore.Store) *Store {
	return &Store{mongo: mongo, disabled: map[ID]struct{}{}}
}

// NewStoreWithRedis builds a Store backed by the shared Redis cache-aside
// in front of Mongo (shared/redisstore's GetGlobalFeaturesCache family) —
// the production path, so a kill-switch flip converges fleet-wide on the
// next read from every replica rather than each one independently riding
// out cacheTTL.
func NewStoreWithRedis(mongo *mongostore.Store, redis *redisstore.Store, log *logger.Logger) *Store {
	return &Store{mongo: mongo, redis: redis, log: log, disabled: map[ID]struct{}{}}
}

// IsEnabled reports whether a feature is currently switched on.
//
// Fails OPEN on every error path: an unreachable Mongo, a decode
// failure, or a nil store all report enabled. A kill switch that
// silently disables the whole bot when its own storage hiccups would be
// far worse than one that briefly fails to disable something — the
// safe direction here is "keep working", the same posture every other
// best-effort lookup in this codebase takes.
func (s *Store) IsEnabled(ctx context.Context, id ID) bool {
	if s == nil || s.mongo == nil {
		return true
	}
	disabled := s.loadDisabled(ctx)
	_, off := disabled[id]
	return !off
}

// Disabled returns a copy of the currently switched-off set — for the
// /superpanel screen, which needs the whole picture at once rather than
// one lookup per row.
func (s *Store) Disabled(ctx context.Context) map[ID]struct{} {
	if s == nil || s.mongo == nil {
		return map[ID]struct{}{}
	}
	return s.loadDisabled(ctx)
}

// SetEnabled persists a switch, updates this replica's local fallback
// cache immediately (so it keeps working the instant Redis becomes
// unavailable), and invalidates the shared Redis cache so every
// replica's very next read — this one included — sees the change
// instead of serving whatever was cached for up to cacheTTL.
func (s *Store) SetEnabled(ctx context.Context, id ID, enabled bool, actorID int64) error {
	if s == nil || s.mongo == nil {
		return nil
	}
	if err := s.mongo.SetGlobalFeatureDisabled(ctx, string(id), !enabled, actorID); err != nil {
		return err
	}
	s.mu.Lock()
	if enabled {
		delete(s.disabled, id)
	} else {
		s.disabled[id] = struct{}{}
	}
	s.fetchedAt = time.Now()
	s.mu.Unlock()

	if s.redis != nil {
		if err := s.redis.ClearGlobalFeaturesCache(ctx); err != nil && s.log != nil {
			s.log.Debug("global features cache: invalidation failed", logger.Error(err))
		}
	}
	return nil
}

// loadDisabled returns the currently disabled set, preferring the shared
// Redis cache (see shared/redisstore/globalfeaturescache.go) so a switch
// flipped on any replica is visible fleet-wide on the very next read
// rather than after each replica's own independent cacheTTL window.
//
// A Redis miss is treated as "go straight to Mongo, then populate Redis"
// rather than "consult the local fallback cache" — the miss is exactly
// what SetEnabled's ClearGlobalFeaturesCache produces on a genuine flip,
// so masking it behind this replica's own possibly-still-fresh local
// cache would silently reintroduce the very convergence delay this cache
// exists to remove. A real Redis error (as opposed to a clean miss) is
// different: Redis being unreachable is an outage, not an invalidation,
// so that path falls back to the old TTL-gated local cache in front of
// Mongo instead of hammering Mongo on every single call for the
// outage's duration.
func (s *Store) loadDisabled(ctx context.Context) map[ID]struct{} {
	if s.redis != nil {
		ids, found, err := s.redis.GetGlobalFeaturesCache(ctx)
		if err == nil {
			if found {
				return idSet(ids)
			}
			// Clean miss (expired, or just invalidated by SetEnabled
			// elsewhere): fetch straight from Mongo and write through,
			// rather than falling back to the local cache below.
			ids, err := s.mongo.GetDisabledFeatures(ctx)
			if err != nil {
				return s.localDisabledSnapshot()
			}
			s.storeLocal(ids)
			if err := s.redis.SetGlobalFeaturesCache(ctx, ids); err != nil && s.log != nil {
				s.log.Debug("global features cache: write-through failed", logger.Error(err))
			}
			return s.localDisabledSnapshot()
		}
		// A real Redis error (connection down, etc.) — degrade to the
		// local TTL-gated cache below rather than a Mongo hit per call.
	}

	s.refreshIfStale(ctx)
	return s.localDisabledSnapshot()
}

// idSet builds a lookup set from a raw id list — shared by the Redis-hit
// and Mongo-fetch paths in loadDisabled.
func idSet(ids []string) map[ID]struct{} {
	set := make(map[ID]struct{}, len(ids))
	for _, id := range ids {
		set[ID(id)] = struct{}{}
	}
	return set
}

// localDisabledSnapshot copies the local fallback cache under lock — the
// same defensive copy Disabled always returned, now reused by
// loadDisabled's every return path.
func (s *Store) localDisabledSnapshot() map[ID]struct{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[ID]struct{}, len(s.disabled))
	for id := range s.disabled {
		out[id] = struct{}{}
	}
	return out
}

// storeLocal replaces the local fallback cache and stamps fetchedAt —
// used both by refreshIfStale (no-Redis path) and loadDisabled's
// Redis-miss-then-Mongo path, so the local cache still doubles as a
// warm fallback the moment Redis itself becomes unavailable.
func (s *Store) storeLocal(ids []string) {
	next := idSet(ids)
	s.mu.Lock()
	s.disabled = next
	s.fetchedAt = time.Now()
	s.mu.Unlock()
}

// refreshIfStale reloads the local fallback cache from Mongo when it has
// aged out — used when no Redis store is configured (NewStore, tests) or
// Redis itself is unreachable. A failed reload keeps the previous set and
// leaves fetchedAt alone, so the next call retries rather than serving an
// empty set as though everything were enabled.
func (s *Store) refreshIfStale(ctx context.Context) {
	s.mu.RLock()
	fresh := time.Since(s.fetchedAt) < cacheTTL
	s.mu.RUnlock()
	if fresh {
		return
	}

	ids, err := s.mongo.GetDisabledFeatures(ctx)
	if err != nil {
		return
	}
	s.storeLocal(ids)
}

// CommandEnabled is the command-gate helper: a command no feature claims
// is always allowed (core moderation has no switch), otherwise its
// owning feature decides.
func (s *Store) CommandEnabled(ctx context.Context, commandID string) bool {
	id, owned := FeatureForCommand(commandID)
	if !owned {
		return true
	}
	return s.IsEnabled(ctx, id)
}

// ToggleEnabled and RouteEnabled are the menu-filter helpers, same
// "unclaimed means always available" rule.
func (s *Store) ToggleEnabled(ctx context.Context, toggleKey string) bool {
	id, owned := FeatureForToggle(toggleKey)
	if !owned {
		return true
	}
	return s.IsEnabled(ctx, id)
}

func (s *Store) RouteEnabled(ctx context.Context, route string) bool {
	id, owned := FeatureForRoute(route)
	if !owned {
		return true
	}
	return s.IsEnabled(ctx, id)
}
