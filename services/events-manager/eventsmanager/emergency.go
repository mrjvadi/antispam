package eventsmanager

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// verifiedCacheTTL is the cache-aside window for pgstore.IsVerified — see
// shared/redisstore/verifiedcache.go's own doc comment for the full TTL
// and invalidation reasoning (Bucket A audit follow-up, 2026-09-08).
const verifiedCacheTTL = 90 * time.Second

// applyEmergencyJoinPolicy handles a new join while Emergency/Under-Attack
// mode is active (plan 008 §9.4) — supersedes every other join-gate
// (captcha/forced-join/forced-add): admitting a member conditionally on a
// captcha during an active raid is still admitting them, which is exactly
// what emergency mode exists to prevent. policy is one of "mute" (default),
// "kick", or "reject" — "reject" only has meaning for a chat_join_request
// (see joinrequest.go); a plain join event with policy "reject" is treated
// as "mute" since the user is already a member and there's nothing left to
// reject.
func (m *Manager) applyEmergencyJoinPolicy(ctx context.Context, groupID, userID int64, lang locale.Lang, policy string) {
	if policy == "kick" {
		req := models.ActionRequest{GroupID: groupID, UserID: userID, Action: models.ActionKick, Reason: "emergency mode active", RuleName: "emergency", Producer: "events-manager/emergency"}
		m.emit(ctx, req.ActionSubject(), req)
		return
	}
	req := models.ActionRequest{GroupID: groupID, UserID: userID, Action: models.ActionMute, Reason: locale.T(lang, "em.emergency_muted"), RuleName: "emergency", Producer: "events-manager/emergency"}
	m.emit(ctx, req.ActionSubject(), req)
}

// isGloballyVerified backs Settings.SkipVerifiedUsers (plan 008 §9.2) — on
// any error (including no Postgres wired, e.g. tests) it fails closed
// (returns false), which keeps the captcha showing rather than silently
// waving an unverified user through.
//
// Cache-aside layer added 2026-09-08 (Bucket A audit follow-up): this is
// called from handleJoin (manager.go) on every plain group join and from
// handleJoinRequestMsg (joinrequest.go) on every chat_join_request, in any
// group with CaptchaEnabled && SkipVerifiedUsers both on — a genuine
// join-hot path, not a command-only check, confirmed by reading both call
// sites' own surrounding context. See
// shared/redisstore/verifiedcache.go's own doc comment for the TTL and
// invalidation reasoning.
func (m *Manager) isGloballyVerified(ctx context.Context, userID int64) bool {
	if m.redis != nil {
		if cached, found, err := m.redis.GetVerifiedCache(ctx, userID); err == nil && found {
			return cached
		}
	}
	if m.pg == nil {
		return false
	}
	verified, err := m.pg.IsVerified(ctx, userID)
	if err != nil {
		return false
	}
	if m.redis != nil {
		if err := m.redis.SetVerifiedCache(ctx, userID, verified, verifiedCacheTTL); err != nil {
			m.log.Warn("set verified cache failed", logger.Error(err), logger.Int64("user_id", userID))
		}
	}
	return verified
}
