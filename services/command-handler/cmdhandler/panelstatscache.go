package cmdhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// panelstatscache.go adds a read-through Redis cache in front of the
// aggregate stats /panel and /superpanel recompute from scratch on every
// single render — dispatcher/blacklist.go's isBlacklisted is this
// codebase's house style for a cache-aside read (check Redis, on a miss
// call the real store then write through with a TTL, fail open on any
// Redis error by falling through to Postgres), generalized here into one
// helper per return shape since six different pgstore methods share the
// exact same cache-aside logic.
//
// No invalidation anywhere in this file, unlike tabchicache.go/
// systemflagcache.go's write-invalidated caches — these seven stats are
// all display-only, and a few-seconds-stale number is the accepted
// tradeoff (per the audit that flagged these as hot, zero-cache queries),
// not a correctness concern. shared/redisstore's panelStatCacheTTL (5s)
// is the single shared TTL every stat below uses.
//
// pgstore.CountGroups is deliberately not wired up here: it has no live
// call site as of this writing (dashboard.go's group-count tile already
// comes from listAllKnownGroupIDs instead — confirmed by grep, not
// assumed), so there is no real call site to put a cache in front of.

// cachedPanelCount is the shared shape for every int64-returning stat
// below (CountPendingReviewQueue, CountRuleRecommendations,
// CountGroupMembersTotal, CountUsers, CountActiveBots): try the cache,
// fall through to fetch on a miss/error, write through on a successful
// fetch.
func (h *Handler) cachedPanelCount(ctx context.Context, name string, fetch func() (int64, error)) (int64, error) {
	if h.redis != nil {
		if raw, found, err := h.redis.GetPanelStatCache(ctx, name); err == nil && found {
			if n, perr := strconv.ParseInt(string(raw), 10, 64); perr == nil {
				return n, nil
			}
		}
	}
	n, err := fetch()
	if err != nil {
		return 0, err
	}
	if h.redis != nil {
		if err := h.redis.SetPanelStatCache(ctx, name, []byte(strconv.FormatInt(n, 10))); err != nil {
			h.log.Debug("panel stat cache write failed", logger.String("stat", name), logger.Error(err))
		}
	}
	return n, nil
}

// countPendingReviewQueueCached wraps pgstore.CountPendingReviewQueue —
// /panel's home-menu review-queue badge, recomputed on every render at
// every call site (paneai.go, panel.go, panelpv.go) before this cache.
func (h *Handler) countPendingReviewQueueCached(ctx context.Context, groupID int64) (int64, error) {
	if h.pg == nil {
		return 0, nil
	}
	return h.cachedPanelCount(ctx, fmt.Sprintf("pending_review:%d", groupID), func() (int64, error) {
		return h.pg.CountPendingReviewQueue(ctx, groupID)
	})
}

// countRuleRecommendationsCached wraps pgstore.CountRuleRecommendations —
// same "recomputed on every /panel render" badge as above, at the same
// three call sites.
func (h *Handler) countRuleRecommendationsCached(ctx context.Context, groupID int64, minSamples int, minDismissalRate float64) (int64, error) {
	if h.pg == nil {
		return 0, nil
	}
	// minSamples/minDismissalRate are always recommendationMinSamples/
	// recommendationMinDismissalRate at every real call site (panel.go's
	// own two constants) — left as explicit parameters here rather than
	// hardcoded so this still behaves correctly if a future caller ever
	// passes different thresholds, but the cache key intentionally omits
	// them (see the doc comment on cachedRuleFalsePositiveStats below for
	// why that's safe).
	return h.cachedPanelCount(ctx, fmt.Sprintf("rule_recommendations:%d", groupID), func() (int64, error) {
		return h.pg.CountRuleRecommendations(ctx, groupID, minSamples, minDismissalRate)
	})
}

// countGroupMembersTotalCached wraps pgstore.CountGroupMembersTotal —
// dashboard.go's fleet-wide "total members" tile.
func (h *Handler) countGroupMembersTotalCached(ctx context.Context) (int64, error) {
	if h.pg == nil {
		return 0, nil
	}
	return h.cachedPanelCount(ctx, "group_members_total", func() (int64, error) {
		return h.pg.CountGroupMembersTotal(ctx)
	})
}

// countUsersCached wraps pgstore.CountUsers — dashboard.go's fleet-wide
// "total users" tile.
func (h *Handler) countUsersCached(ctx context.Context) (int64, error) {
	if h.pg == nil {
		return 0, nil
	}
	return h.cachedPanelCount(ctx, "users_total", func() (int64, error) {
		return h.pg.CountUsers(ctx)
	})
}

// countActiveBotsCached wraps pgstore.CountActiveBots — dashboard.go's
// fleet-wide "bot health" tile.
func (h *Handler) countActiveBotsCached(ctx context.Context) (int64, error) {
	if h.pg == nil {
		return 0, nil
	}
	return h.cachedPanelCount(ctx, "active_bots_total", func() (int64, error) {
		return h.pg.CountActiveBots(ctx)
	})
}

// getRuleFalsePositiveStatsCached wraps pgstore.GetRuleFalsePositiveStats
// — recommendations.go's per-group "پیشنهادها" list, JSON-cached as a
// slice rather than a single count (unlike cachedPanelCount above).
//
// The cache key deliberately omits minSamples/minDismissalRate: both are
// always panel.go's own recommendationMinSamples/
// recommendationMinDismissalRate constants at every real call site in
// this codebase, so keying by groupID alone can never actually collide
// two different threshold pairs onto the same cached answer. A future
// caller that genuinely needs a different threshold pair would need to
// fold them into the key too.
func (h *Handler) getRuleFalsePositiveStatsCached(ctx context.Context, groupID int64, minSamples int, minDismissalRate float64) ([]pgstore.RuleStat, error) {
	if h.pg == nil {
		return nil, nil
	}
	name := fmt.Sprintf("rule_fp_stats:%d", groupID)
	if h.redis != nil {
		if raw, found, err := h.redis.GetPanelStatCache(ctx, name); err == nil && found {
			var stats []pgstore.RuleStat
			if json.Unmarshal(raw, &stats) == nil {
				return stats, nil
			}
		}
	}
	stats, err := h.pg.GetRuleFalsePositiveStats(ctx, groupID, minSamples, minDismissalRate)
	if err != nil {
		return nil, err
	}
	if h.redis != nil {
		if raw, merr := json.Marshal(stats); merr == nil {
			if err := h.redis.SetPanelStatCache(ctx, name, raw); err != nil {
				h.log.Debug("panel stat cache write failed", logger.String("stat", name), logger.Error(err))
			}
		}
	}
	return stats, nil
}

// getTopViolationRulesCached wraps pgstore.GetTopViolationRules —
// dashboard.go's fleet-wide "top violation types this week" line.
//
// The cache key includes limit since, unlike the thresholds above, a
// different limit is a real behavioral difference (a different result
// slice), not just a different way of asking for the same answer.
func (h *Handler) getTopViolationRulesCached(ctx context.Context, limit int) ([]pgstore.RuleViolationCount, error) {
	if h.pg == nil {
		return nil, nil
	}
	name := fmt.Sprintf("top_violation_rules:%d", limit)
	if h.redis != nil {
		if raw, found, err := h.redis.GetPanelStatCache(ctx, name); err == nil && found {
			var rules []pgstore.RuleViolationCount
			if json.Unmarshal(raw, &rules) == nil {
				return rules, nil
			}
		}
	}
	rules, err := h.pg.GetTopViolationRules(ctx, limit)
	if err != nil {
		return nil, err
	}
	if h.redis != nil {
		if raw, merr := json.Marshal(rules); merr == nil {
			if err := h.redis.SetPanelStatCache(ctx, name, raw); err != nil {
				h.log.Debug("panel stat cache write failed", logger.String("stat", name), logger.Error(err))
			}
		}
	}
	return rules, nil
}
