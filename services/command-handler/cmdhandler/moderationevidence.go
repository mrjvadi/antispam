package cmdhandler

import (
	"context"
	"encoding/json"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// moderationevidence.go captures what an admin's manual moderation
// decision was actually about — prog.md §32.4's false-negative signal.
//
// The problem this solves (2026-08-18): audit_log already recorded that an
// admin banned someone, but nothing about the content. violation_evidence
// only has rows for violations the BOT caught, which is precisely when a
// false negative is not happening. So an admin removing a spammer by hand
// taught the system nothing about what that spam looked like, and the
// domain miner could only ever re-confirm domains the link lock already
// blocked. Snapshotting the target's recent message features at the
// moment of the action is the missing link.

// recentFeaturesLookback is how many of the target's recent messages are
// attached to one manual action — matching how an admin actually
// decides, which is about a user's recent conduct rather than only the
// single message being replied to.
const recentFeaturesLookback = 10

// manualModerationActions are the actions worth learning from: each one
// expresses an admin's judgement about a specific PERSON, so that
// person's recent messages are legitimate evidence of what prompted it.
//
// Three deliberate exclusions:
//
//   - purge/spurge (2026-08-18, user's own point: "بعضی از کامند ها
//     نیازی به یاد گیری نیست مثل purge چون برای حذف تعدادی پیام هست").
//     Purge deletes a RANGE of messages — it sweeps up everyone who
//     happened to be talking in that range, including entirely innocent
//     conversation, and carries no judgement about any individual. Mining
//     it would teach the system that ordinary chat is spam. Purge also
//     has no single target_id to attribute evidence to at all.
//   - del, for the same range-vs-person reason at smaller scale: it acts
//     on one message, not on a user, so attaching that user's whole
//     recent history to it overstates what the admin actually decided.
//     A manual /del still counts toward the coverage-gap signal in
//     pgstore.GetCoverageGap — "the bot should have caught that" — which
//     is the honest use of it.
//   - unban/unmute/unwarn: those are the false-POSITIVE signal, mined
//     separately from audit_log by learning-worker. Treating a reversal
//     as evidence of bad content would invert its meaning entirely.
//
// Note purge/spurge/del never reach this map's call site anyway — handle()
// dispatches them to their own handlers and returns early. This map is
// the explicit statement of intent, and the test in
// moderationevidence_test.go is what keeps it that way.
var manualModerationActions = map[models.ActionType]bool{
	models.ActionBan:  true,
	models.ActionMute: true,
	models.ActionKick: true,
	models.ActionWarn: true,
}

// recordModerationEvidence snapshots the target's recent message features
// alongside one manual admin action. Strictly best-effort and never
// blocking: an admin's ban must land whether or not learning bookkeeping
// succeeds, so every failure is logged and swallowed.
//
// Lever 2 batching (Bucket C item 2, this task): the final write used to be
// a synchronous h.pg.RecordModerationEvidence call, right here, inline —
// one Postgres INSERT per manual admin action. It now publishes a
// models.ModerationEvidenceRecordedEvent instead and returns; a dedicated
// NATS pull consumer (services/command-handler/cmdhandler/
// moderationevidencebatch.go) accumulates many of these across possibly
// many admin actions fleet-wide and writes them as one Postgres transaction
// via pgstore.RecordModerationEvidenceBatch. command-handler is the sole
// caller of pgstore.RecordModerationEvidence anywhere in this repo (action-
// worker, despite executing the admin's actual ban/mute/kick/warn, never
// calls it), so command-handler is the consumer's natural home — same
// "the sole publisher owns the consumer" placement groupmemberbatch.go's
// own doc comment establishes.
//
// Staleness trade-off (documented explicitly): the learning-worker miner
// (GetAdminActionedDomains/GetUniversalAdminActionedDomains) now sees a
// manual action's evidence up to the batch consumer's own max-wait later
// than before. The miner already runs periodically, not on every action, so
// this is a timing curiosity, not a correctness change — see this task's
// own status write-up in plans/091 for the full reasoning.
func (h *Handler) recordModerationEvidence(ctx context.Context, groupID, targetID, adminID int64, action string) {
	if h.pg == nil || h.redis == nil || h.pub == nil || groupID == 0 || targetID == 0 {
		return
	}

	features, err := h.redis.GetRecentFeatures(ctx, groupID, targetID, recentFeaturesLookback)
	if err != nil {
		h.log.Debug("moderation evidence: feature lookup failed", logger.Error(err),
			logger.Int64("group_id", groupID))
		return
	}
	if len(features) == 0 {
		// Nothing buffered — the user may have said nothing recently, or
		// the buffer expired. Recording an empty row would only add noise
		// to the miner, so skip rather than store a fact-free row.
		return
	}

	blob, err := json.Marshal(features)
	if err != nil {
		return
	}

	// bot_missed distinguishes §32.4's strict case (the bot did nothing
	// and a human had to step in) from an admin escalating something the
	// bot had already flagged. Derived from whether any of the buffered
	// messages had already drawn an automated violation — approximated
	// here by the absence of a recent automated audit entry for this
	// target, which is the cheapest honest signal available at this point.
	//
	// Still queried synchronously here, not deferred to the batch consumer:
	// this read has nothing to do with the write this task decouples, and
	// keeping it here means the published event already carries the fully
	// resolved bot_missed verdict — the consumer only ever needs to write,
	// never to make this same judgement call again with possibly staler
	// audit_log data by the time its own batch fires.
	botMissed := true
	if recent, err := h.recentAutomatedActionExists(ctx, groupID, targetID); err == nil {
		botMissed = !recent
	}

	evt := models.ModerationEvidenceRecordedEvent{
		Envelope:  models.NewEventEnvelope("command-handler", 0, 0),
		GroupID:   groupID,
		UserID:    targetID,
		AdminID:   adminID,
		Action:    action,
		BotMissed: botMissed,
		Features:  blob,
	}
	if err := h.pub.Publish(ctx, models.SubjectModerationEvidenceRecorded, evt); err != nil {
		h.log.Debug("moderation evidence: publish failed", logger.Error(err),
			logger.Int64("group_id", groupID))
	}
}

// recentAutomatedActionCacheTTL is the cache-aside window for
// pgstore.RecentAutomatedActionExists — see
// shared/redisstore/recentactioncache.go's own doc comment for why a short
// TTL with no write-side invalidation is the right shape here (Bucket A
// audit follow-up, 2026-09-08).
const recentAutomatedActionCacheTTL = 5 * time.Second

// recentAutomatedActionExists wraps pgstore.RecentAutomatedActionExists
// with the same Redis cache-aside layer this task's other three caches
// use — a cache hit costs one Redis round trip instead of one Postgres
// round trip, on a call site that fires once per manual admin moderation
// action (ban/mute/kick/warn), the same event a burst of raid cleanup
// could fire many times in a few seconds. Fails open to "not recent"
// (botMissed=true) on any error, matching this function's sole caller's
// own existing fail-open behavior.
func (h *Handler) recentAutomatedActionExists(ctx context.Context, groupID, userID int64) (bool, error) {
	if h.redis != nil {
		if cached, found, err := h.redis.GetRecentAutomatedActionCache(ctx, groupID, userID); err == nil && found {
			return cached, nil
		}
	}
	if h.pg == nil {
		return false, nil
	}
	exists, err := h.pg.RecentAutomatedActionExists(ctx, groupID, userID)
	if err != nil {
		return false, err
	}
	if h.redis != nil {
		if err := h.redis.SetRecentAutomatedActionCache(ctx, groupID, userID, exists, recentAutomatedActionCacheTTL); err != nil {
			h.log.Warn("set recent-automated-action cache failed", logger.Error(err),
				logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
		}
	}
	return exists, nil
}
