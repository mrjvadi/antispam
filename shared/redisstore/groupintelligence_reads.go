// Group Intelligence's read-back path (plan 011 §18 Phase C item 4, plan
// 060) — separated from groupintelligence.go's write path (observeEvent/
// claimAnalysis/completeAnalysis/failAnalysis) by concern, matching this
// project's own file-organization convention (split by responsibility
// rather than letting one file accumulate every direction of traffic).
// Every read here is a plain HGETALL/SCARD passthrough, but per this
// project's standing rule every Redis operation — including a single read
// — goes through redis.NewScript, never a bare client call; mirrors
// shared/redisstore/botregistry.go's own visibilityFactsGetScript
// (`return redis.call('HGETALL', KEYS[1])`) exactly rather than inventing
// a second convention for the same shape.
//
// services/group-intelligence (plan 060) is these three functions' first
// and only call site: (s *Service) LocalProfile assembles §18 Phase C item
// 4's local aggregate/profile — volume, media mix, reply/edit/command/
// forward ratio, activity buckets — by reading back exactly what
// observeEventScript already wrote, never a second source of truth.
package redisstore

import (
	"context"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"
)

// giBucketSnapshotScript reads back gi:bucket:{group_id}:{window_bucket}'s
// entire hash in one call — message_count, edit_count, kind:<message_kind>
// (media mix), reply_count/command_count/forwarded_count/inline_bot_count.
var giBucketSnapshotScript = redis.NewScript(`return redis.call('HGETALL', KEYS[1])`)

// GIBucketSnapshot returns gi:bucket:{group_id}:{window_bucket}'s raw
// field/value pairs, decoded as strings — the caller (services/group-
// intelligence's profile assembly) owns parsing individual fields into
// typed counters, since this file has no opinion on which fields a future
// caller cares about beyond what observeEventScript itself writes. An
// empty, non-nil map (not an error) is returned for a window_bucket with
// no recorded activity (or one that already expired) — that's a normal,
// expected "nothing observed yet" state, not a failure.
func (s *Store) GIBucketSnapshot(ctx context.Context, groupID int64, windowBucket string) (map[string]string, error) {
	if groupID == 0 {
		return nil, fmt.Errorf("gi bucket snapshot: group id is required")
	}
	if windowBucket == "" {
		return nil, fmt.Errorf("gi bucket snapshot: window bucket is required")
	}
	key := giBucketKey(groupID, windowBucket)
	res, err := giBucketSnapshotScript.Run(ctx, s.rdb, []string{key}).Result()
	if err != nil {
		return nil, fmt.Errorf("gi bucket snapshot script: %w", err)
	}
	return decodeGIHashPairs(res)
}

// giContributorCountScript reads back gi:contributors:{group_id}:{window_bucket}'s
// SCARD — the unique-contributor count for that window.
var giContributorCountScript = redis.NewScript(`return redis.call('SCARD', KEYS[1])`)

// GIContributorCount returns the unique-contributor count for one
// (group_id, window_bucket) pair. 0 (not an error) for a window with no
// recorded contributors yet or one that already expired.
func (s *Store) GIContributorCount(ctx context.Context, groupID int64, windowBucket string) (int64, error) {
	if groupID == 0 {
		return 0, fmt.Errorf("gi contributor count: group id is required")
	}
	if windowBucket == "" {
		return 0, fmt.Errorf("gi contributor count: window bucket is required")
	}
	key := giContributorsKey(groupID, windowBucket)
	res, err := giContributorCountScript.Run(ctx, s.rdb, []string{key}).Result()
	if err != nil {
		return 0, fmt.Errorf("gi contributor count script: %w", err)
	}
	return giReplyInt(res)
}

// giHourBucketsScript reads back gi:hourbucket:{group_id}'s entire hash —
// hour-of-week (0-167, as a field name) to message count.
var giHourBucketsScript = redis.NewScript(`return redis.call('HGETALL', KEYS[1])`)

// GIHourBuckets returns groupID's hour-of-week activity histogram as
// hour(0-167) -> message count. A field that isn't parseable as an integer
// in [0, 167] is skipped rather than erroring the whole call — defensive
// only; nothing in this file can ever write such a field itself (every
// writer bounds HourOfWeek via GIObserveEventInput.validate before it
// reaches Redis), but a read path trusting its own write path's future
// invariants forever is exactly the kind of assumption plan 011 §8.3 warns
// against ("O(N) روی sample بزرگ یا key scan انجام ندهد" — bounded, defensive
// parsing, not blind trust).
func (s *Store) GIHourBuckets(ctx context.Context, groupID int64) (map[int]int64, error) {
	if groupID == 0 {
		return nil, fmt.Errorf("gi hour buckets: group id is required")
	}
	key := giHourBucketKey(groupID)
	res, err := giHourBucketsScript.Run(ctx, s.rdb, []string{key}).Result()
	if err != nil {
		return nil, fmt.Errorf("gi hour buckets script: %w", err)
	}
	pairs, err := decodeGIHashPairs(res)
	if err != nil {
		return nil, err
	}
	out := make(map[int]int64, len(pairs))
	for field, val := range pairs {
		hour, err := strconv.Atoi(field)
		if err != nil || hour < 0 || hour > 167 {
			continue
		}
		count, err := strconv.ParseInt(val, 10, 64)
		if err != nil {
			continue
		}
		out[hour] = count
	}
	return out, nil
}

// decodeGIHashPairs decodes an HGETALL-shaped Lua passthrough reply (a flat
// []any of alternating field/value strings) into a map — mirrors
// GetBotVisibilityFacts's identical decode loop in botregistry.go rather
// than inventing a second one for the same reply shape.
func decodeGIHashPairs(res any) (map[string]string, error) {
	pairs, ok := res.([]any)
	if !ok {
		return nil, fmt.Errorf("unexpected reply shape %#v", res)
	}
	out := make(map[string]string, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		k, kok := pairs[i].(string)
		v, vok := pairs[i+1].(string)
		if !kok || !vok {
			continue
		}
		out[k] = v
	}
	return out, nil
}
