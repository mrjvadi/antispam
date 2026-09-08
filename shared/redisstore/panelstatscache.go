package redisstore

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// panelstatscache.go caches the handful of aggregate stats
// /panel and /superpanel recompute from scratch on every single render:
// pgstore's CountPendingReviewQueue, GetRuleFalsePositiveStats,
// CountRuleRecommendations, GetTopViolationRules, CountGroupMembersTotal,
// CountUsers and CountActiveBots — see each one's own call site in
// services/command-handler/cmdhandler (dashboard.go, panel.go, panelpv.go,
// paneai.go, recommendations.go) for which. (pgstore.CountGroups has no
// live call site as of this writing — dashboard.go's group-count tile
// already gets its number from listAllKnownGroupIDs instead — so this
// file only caches the six that actually run.)
//
// All seven are display-only: an admin re-opening a panel screen a few
// times in a row should not each cost a fresh heavy aggregate query, and
// a few-seconds-stale count is explicitly an accepted tradeoff here (per
// the audit that flagged these) rather than something needing
// invalidation the way TabchiStatus or the global automation flag do —
// simpler than either of those, just expire-and-refetch. Held as raw
// bytes rather than one typed method per stat: the values here are a mix
// of plain int64 counts and small JSON-shaped slices
// ([]pgstore.RuleStat, []pgstore.RuleViolationCount), and importing
// pgstore's result types into this package just to give each its own
// typed cache method would add real coupling for no behavioral gain —
// the command-handler call sites already know their own shapes and do
// their own strconv/json encoding, exactly as they already own the
// TTL/key-naming choice below.
//
// panelStatCacheTTL: "a few seconds" per the audit — long enough that a
// burst of panel opens/refreshes across one or several admins collapses
// into one real query, short enough that the numbers still feel live
// rather than stuck.
const panelStatCacheTTL = 5 * time.Second

// PanelStatCacheTTL exposes panelStatCacheTTL to callers outside this
// package (command-handler) so every call site shares one source of
// truth for the window instead of redeclaring the same constant.
const PanelStatCacheTTL = panelStatCacheTTL

func panelStatCacheKey(name string) string {
	return fmt.Sprintf("panelstat:%s", name)
}

// GetPanelStatCache returns the cached raw bytes for a named stat
// (found=false, no error, on a cache miss).
func (s *Store) GetPanelStatCache(ctx context.Context, name string) (raw []byte, found bool, err error) {
	v, err := getScript.Run(ctx, s.rdb, []string{panelStatCacheKey(name)}).Text()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(v), true, nil
}

// SetPanelStatCache populates the cache for a named stat with a fresh
// panelStatCacheTTL window.
func (s *Store) SetPanelStatCache(ctx context.Context, name string, raw []byte) error {
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{panelStatCacheKey(name)}, raw, int(panelStatCacheTTL.Seconds())).Result()
	return err
}
