package redisstore

import (
	"context"
	"fmt"
	"math/rand"
	"time"

	"github.com/redis/go-redis/v9"
)

// antibetrayal.go backs plan 090's Anti-Betrayal feature (ضد خیانت): a
// rolling per-(group, admin) counter of Ban+Mute actions that admin has
// actually performed, checked against a group-configured threshold so a
// rogue or compromised admin mass-restricting members gets auto-demoted.
// Split into its own file rather than added to store.go — a distinct
// feature/concern from every other helper in that file, matching this
// project's own file-organization standing rule.

// antiBetrayalIncrScript implements a SLIDING window, not a fixed one —
// deliberate, not the default incrWithTTLScript shape every other counter
// in this package uses. A fixed window (INCR + EXPIRE, resetting to zero on
// a wall-clock boundary) has a real boundary bug for exactly this feature:
// an admin who bans 8 members in the last second of one window and 8 more
// in the first second of the next would never be flagged, despite 16 bans
// in two seconds — the two windows are counted independently. A sliding
// window (a per-action sorted-set member, score = the action's own
// timestamp, evicting anything older than the window on every call) has no
// such boundary: "how many actions in the last N minutes, as of right now"
// is always the true rolling count, regardless of where a wall-clock window
// edge happens to fall. Anti-Betrayal is specifically a threshold-abuse
// detector, so the fixed-window undercount is the one failure mode that
// must not exist here.
//
// Each call: evict every member older than the window, add this action as a
// new member (scored by its own timestamp), refresh the key's TTL (a safety
// net so an admin who trips this once and never acts again doesn't leave a
// key alive forever), then return the member count — the caller compares
// this against the group's configured threshold.
var antiBetrayalIncrScript = redis.NewScript(`
	local key = KEYS[1]
	local now = tonumber(ARGV[1])
	local windowSecs = tonumber(ARGV[2])
	local member = ARGV[3]
	redis.call('ZREMRANGEBYSCORE', key, '-inf', now - windowSecs)
	redis.call('ZADD', key, now, member)
	redis.call('EXPIRE', key, windowSecs)
	return redis.call('ZCARD', key)
`)

// antiBetrayalResetScript backs ResetAntiBetrayal — used after a demotion
// actually fires, so the same admin (now demoted, and in practice unable to
// issue another ban/mute at all — the permission check upstream denies it)
// doesn't leave a stale, already-over-threshold counter that would
// re-trigger a second ActionDemote publish on every remaining action within
// the old window, if one somehow still landed (e.g. queued moments before
// the demotion actually applied).
var antiBetrayalResetScript = redis.NewScript(`return redis.call('DEL', KEYS[1])`)

func antiBetrayalKey(groupID, adminID int64) string {
	return fmt.Sprintf("antibetrayal:%d:%d", groupID, adminID)
}

// IncrAntiBetrayal records one Ban/Mute action an admin actually performed
// (action-worker calls this only after the real Telegram call succeeds —
// see actionworker's own hook) and returns how many such actions that same
// admin has performed in this group within the trailing window.
//
// The window is anchored to time.Now() on every call, not to a fixed
// wall-clock boundary — see antiBetrayalIncrScript's own doc comment for
// why that's the deliberate sliding-window design. member must be unique
// per call (two actions in the same second must both count) — this
// package generates one internally so callers never need to invent their
// own uniqueness scheme.
func (s *Store) IncrAntiBetrayal(ctx context.Context, groupID, adminID int64, window time.Duration) (count int64, err error) {
	now := time.Now().Unix()
	member := fmt.Sprintf("%d.%d", now, rand.Int63())
	n, err := antiBetrayalIncrScript.Run(ctx, s.rdb, []string{antiBetrayalKey(groupID, adminID)},
		now, int(window.Seconds()), member).Int64()
	if err != nil {
		return 0, fmt.Errorf("anti-betrayal incr script: %w", err)
	}
	return n, nil
}

// ResetAntiBetrayal clears an admin's rolling counter in a group — called
// once a demotion for exceeding the threshold has actually been published,
// so a straggling action queued just before the demotion applied doesn't
// re-trigger a second demote publish. Best-effort: a failure here only
// risks a harmless duplicate ActionDemote later (see antiBetrayalResetScript's
// own doc comment), never a missed one.
func (s *Store) ResetAntiBetrayal(ctx context.Context, groupID, adminID int64) error {
	_, err := antiBetrayalResetScript.Run(ctx, s.rdb, []string{antiBetrayalKey(groupID, adminID)}).Result()
	return err
}
