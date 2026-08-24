package cmdhandler

import (
	"context"
	"encoding/json"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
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
func (h *Handler) recordModerationEvidence(ctx context.Context, groupID, targetID, adminID int64, action string) {
	if h.pg == nil || h.redis == nil || groupID == 0 || targetID == 0 {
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
	botMissed := true
	if recent, err := h.pg.RecentAutomatedActionExists(ctx, groupID, targetID); err == nil {
		botMissed = !recent
	}

	if err := h.pg.RecordModerationEvidence(ctx, pgstore.ModerationEvidence{
		GroupID:   groupID,
		UserID:    targetID,
		AdminID:   adminID,
		Action:    action,
		BotMissed: botMissed,
		Features:  blob,
	}); err != nil {
		h.log.Debug("moderation evidence: write failed", logger.Error(err),
			logger.Int64("group_id", groupID))
	}
}
