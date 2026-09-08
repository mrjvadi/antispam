package redisstore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/redis/go-redis/v9"
)

// globalfeaturescache.go caches mongostore.GetDisabledFeatures' result —
// shared/features.Store.IsEnabled/Disabled is consulted on essentially
// every command and every menu render, across every horizontally-scaled
// service (command-handler, message-analyzer, action-worker, ...). Before
// this file, that Store cached the disabled set in its own process memory
// (a sync.RWMutex + map[ID]struct{}, 15s TTL) — explicitly defended in its
// own now-stale doc comment as "deliberately not a Redis cache like
// groupsettings" on the theory that every replica independently converging
// was simpler than a shared invalidation protocol. Under this project's
// standing no-in-process-cross-instance-state rule that reasoning no
// longer holds: a fleet-wide kill-switch flip took up to 15s to converge
// PER REPLICA independently, not fleet-wide at once — an operator hitting
// "disable" in /superpanel could see it take effect on their own replica
// immediately (Store.SetEnabled already updates its caller's local map)
// while a different replica serving the very next request from a group
// member kept the feature on for up to another 15s.
//
// This follows tabchicache.go/systemflagcache.go's exact shape: one small
// JSON-encoded value (the disabled-id list, rarely more than a handful of
// entries) behind a single Redis key, short TTL as a safety net, plus
// write-through invalidation from Store.SetEnabled so the operator who
// just flipped a switch — and every other replica's very next read — sees
// it immediately rather than riding out the TTL.
const globalFeaturesCacheTTL = 15 * time.Second

const globalFeaturesCacheKey = "features:disabled"

// GetGlobalFeaturesCache returns the cached disabled-feature-id list
// (found=false, no error, on a cache miss — including a key that never
// existed and one that has since expired).
func (s *Store) GetGlobalFeaturesCache(ctx context.Context) (disabled []string, found bool, err error) {
	v, err := getScript.Run(ctx, s.rdb, []string{globalFeaturesCacheKey}).Text()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var ids []string
	if err := json.Unmarshal([]byte(v), &ids); err != nil {
		return nil, false, err
	}
	return ids, true, nil
}

// SetGlobalFeaturesCache populates the cache with a fresh
// globalFeaturesCacheTTL window. A nil slice marshals to a valid empty
// JSON array ("null" is also handled fine by json.Unmarshal into a nil
// slice on read), so "nothing is disabled" round-trips through this cache
// exactly like tabchicache.go's empty-string case — a real, meaningful
// answer, not "nothing cached yet".
func (s *Store) SetGlobalFeaturesCache(ctx context.Context, disabled []string) error {
	if disabled == nil {
		disabled = []string{}
	}
	blob, err := json.Marshal(disabled)
	if err != nil {
		return err
	}
	_, err = setWithTTLScript.Run(ctx, s.rdb, []string{globalFeaturesCacheKey}, blob, int(globalFeaturesCacheTTL.Seconds())).Result()
	return err
}

// ClearGlobalFeaturesCache invalidates the cached disabled-feature list —
// called by shared/features.Store.SetEnabled right after it persists a
// change to Mongo, so the very next GetGlobalFeaturesCache call across the
// whole fleet misses and re-reads Mongo rather than serving a stale set
// for up to globalFeaturesCacheTTL. Deleting the key rather than writing
// the new known value follows ClearTabchiStatusCache's own reasoning: the
// next read simply re-fetches from Mongo, so this can never drift from
// whatever the write path actually persisted.
func (s *Store) ClearGlobalFeaturesCache(ctx context.Context) error {
	_, err := delScript.Run(ctx, s.rdb, []string{globalFeaturesCacheKey}).Result()
	return err
}
