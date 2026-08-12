package redisstore

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// Rule Repository v1 compiled-snapshot cache (plan 009 §15.3). Redis is
// never the source of truth here — Mongo's rule_definitions
// (shared/mongostore) is. These are thin cache helpers only: no compiler
// exists yet (plan 009 §7.2), so SetRuleSnapshot/SetVariantSnapshot store
// whatever opaque bytes a future compiled-rule-set producer hands them,
// unexamined; nothing in this codebase calls these yet. Uses the existing
// generic getScript/setWithTTLScript/delScript (every Redis access in this
// project goes through Lua, even a single GET/SET/DEL — see store.go's own
// doc comment) rather than new bespoke scripts, since the shape is
// identical to the existing per-group settings cache.

func ruleSnapshotKey(groupID int64, version int) string {
	return fmt.Sprintf("rules:snapshot:%d:%d", groupID, version)
}

func activeRuleVersionKey(groupID int64) string {
	return fmt.Sprintf("rules:active:%d", groupID)
}

func variantSnapshotKey(scope string, id string, version int) string {
	return fmt.Sprintf("variants:snapshot:%s:%s:%d", scope, id, version)
}

// GetRuleSnapshot returns a group's compiled rule-set bytes for one
// version. found=false, no error, on a cache miss — callers rebuild from
// Mongo and repopulate via SetRuleSnapshot, per §15.3's "cache miss ->
// Mongo rebuild" rule.
func (s *Store) GetRuleSnapshot(ctx context.Context, groupID int64, version int) (data []byte, found bool, err error) {
	text, err := getScript.Run(ctx, s.rdb, []string{ruleSnapshotKey(groupID, version)}).Text()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(text), true, nil
}

// SetRuleSnapshot populates the cache for one (group, version) with a
// fixed TTL — §15.3 specifies a 10-minute sliding TTL for the active
// group; this is the plain fixed-TTL primitive, sliding behavior (via
// GETEX on read, matching GetRawGroupSettings) is left to whichever
// consumer eventually calls this, once one exists.
func (s *Store) SetRuleSnapshot(ctx context.Context, groupID int64, version int, data []byte, ttl time.Duration) error {
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{ruleSnapshotKey(groupID, version)}, data, int(ttl.Seconds())).Result()
	return err
}

// InvalidateRuleSnapshot removes one cached (group, version) snapshot —
// §15.3's "invalidation on rules.changed."
func (s *Store) InvalidateRuleSnapshot(ctx context.Context, groupID int64, version int) error {
	_, err := delScript.Run(ctx, s.rdb, []string{ruleSnapshotKey(groupID, version)}).Result()
	return err
}

// GetActiveRuleVersion returns which compiled version is currently active
// for a group. found=false on a cache miss.
func (s *Store) GetActiveRuleVersion(ctx context.Context, groupID int64) (version int, found bool, err error) {
	n, err := getScript.Run(ctx, s.rdb, []string{activeRuleVersionKey(groupID)}).Int()
	if err == redis.Nil {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return n, true, nil
}

// SetActiveRuleVersion records which version is active for a group.
func (s *Store) SetActiveRuleVersion(ctx context.Context, groupID int64, version int, ttl time.Duration) error {
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{activeRuleVersionKey(groupID)}, strconv.Itoa(version), int(ttl.Seconds())).Result()
	return err
}

// GetVariantSnapshot / SetVariantSnapshot mirror GetRuleSnapshot /
// SetRuleSnapshot for the Synonym/Variant Dictionary's own compiled
// snapshot cache (plan 009 §6, §15.3) — scope is "global"|"federation"|
// "group", id is that scope's identifier as a string.
func (s *Store) GetVariantSnapshot(ctx context.Context, scope, id string, version int) (data []byte, found bool, err error) {
	text, err := getScript.Run(ctx, s.rdb, []string{variantSnapshotKey(scope, id, version)}).Text()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(text), true, nil
}

func (s *Store) SetVariantSnapshot(ctx context.Context, scope, id string, version int, data []byte, ttl time.Duration) error {
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{variantSnapshotKey(scope, id, version)}, data, int(ttl.Seconds())).Result()
	return err
}
