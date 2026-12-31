// Package cmdhandler's points.go: /points, /leaderboard, /checkin,
// /addpoints (plan 008 §14.1). Explicitly optional/P3 — never required for
// moderation. Automatic per-message point awarding ("امتیاز بر اساس نوع
// پیام") is deliberately deferred: it would need a new dependency on
// message-analyzer's hot path for a feature whose exact award/anti-cheat
// tuning is genuinely undecided, so /checkin (an idempotent, self-
// contained daily award) is this pass's actual earning mechanism —
// flagged as a follow-up, not silently dropped.
package cmdhandler

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// defaultCheckinPoints/defaultPointsPerLevel are system defaults used
// when a group hasn't set its own (plan 008 §14.1's per-group level rule).
const (
	defaultCheckinPoints  = 10
	defaultPointsPerLevel = 100
)

func resolvePointsPerLevel(perLevel int) int {
	if perLevel <= 0 {
		return defaultPointsPerLevel
	}
	return perLevel
}

func (h *Handler) handlePointsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	if h.pg == nil {
		return
	}
	balance, err := h.pg.GetPointsBalance(ctx, event.ChatID, event.UserID)
	if err != nil {
		h.log.Warn("points: balance lookup failed", logger.Error(err))
		return
	}
	perLevel := defaultPointsPerLevel
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		perLevel = resolvePointsPerLevel(snap.Settings.PointsPerLevel)
	}
	level := balance / int64(perLevel)
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.points_result", balance, level))
}

func (h *Handler) handleLeaderboardCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	if h.pg == nil {
		return
	}
	// period words come from config/locale/enums.yaml (shared/enumwords), not a
	// hardcoded fa/en switch — 2026-08-18, explicit user request: a
	// hardcoded switch here meant every future language needed a Go
	// source edit; the word list is now a pure JSON edit instead.
	var since *time.Time
	if period, ok := enumwords.Resolve("points_period", event.Args); ok {
		switch period {
		case "daily":
			t := time.Now().Add(-24 * time.Hour)
			since = &t
		case "weekly":
			t := time.Now().Add(-7 * 24 * time.Hour)
			since = &t
		case "monthly":
			t := time.Now().Add(-30 * 24 * time.Hour)
			since = &t
		}
	}
	entries, err := h.pg.GetLeaderboard(ctx, event.ChatID, since, 10)
	if err != nil || len(entries) == 0 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.leaderboard_empty"))
		return
	}
	ids := make([]int64, len(entries))
	for i, e := range entries {
		ids[i] = e.UserID
	}
	// Resolved concurrently (parallel.go) — ten sequential live
	// getChatMember calls on a cold cache is not what /leaderboard should
	// cost one JetStream processing slot. Ranking order is unchanged.
	labels := h.userLabels(ctx, event.ChatID, ids)
	lines := make([]string, 0, len(entries))
	for i, e := range entries {
		lines = append(lines, locale.T(lang, "cmd.leaderboard_line", i+1, locale.Mention(e.UserID, labels[i]), e.Points))
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.leaderboard_header", strings.Join(lines, "\n")))
}

func (h *Handler) handleCheckinCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	if h.pg == nil {
		return
	}
	claimed, err := h.pg.TryCheckin(ctx, event.ChatID, event.UserID)
	if err != nil {
		h.log.Warn("checkin: failed", logger.Error(err))
		return
	}
	if !claimed {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.checkin_already"))
		return
	}
	if err := h.pg.AddPoints(ctx, event.ChatID, event.UserID, defaultCheckinPoints, "checkin", "", 0); err != nil {
		h.log.Warn("checkin: award failed", logger.Error(err))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.checkin_done", defaultCheckinPoints))
}

// handleAddPointsCommand: "/addpoints <n>" (reply) or "/addpoints <n>"
// with a numeric target already resolved by resolveTarget — n can be
// negative for a manual deduction. actorID is always set (unlike
// /checkin's system award) so the ledger distinguishes admin adjustments.
func (h *Handler) handleAddPointsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil || targetID == 0 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.addpoints_usage"))
		return
	}
	reason := strings.TrimSpace(event.Args)
	amountStr := reason
	if event.TargetID == 0 {
		// No reply — first token was the target, second is the amount.
		fields := strings.Fields(reason)
		if len(fields) < 2 {
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.addpoints_usage"))
			return
		}
		amountStr = fields[1]
	} else {
		amountStr = strings.TrimSpace(reason)
	}
	amount, err := commands.Atoi(amountStr)
	if err != nil || amount == 0 || h.pg == nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.addpoints_usage"))
		return
	}
	if err := h.pg.AddPoints(ctx, event.ChatID, targetID, amount, "manual", "", event.UserID); err != nil {
		h.log.Error("addpoints: failed", logger.Error(err))
		return
	}
	// A negative amount is a real, documented feature (this function's own
	// doc comment: "n can be negative for a manual deduction") — but
	// cmd.addpoints_done's wording ("[ N ] امتیاز ... اضافه شد" / "added")
	// only ever made sense for a positive N. Found live 2026-09-06: /addpoints
	// with a negative amount rendered "[ -20 ] points added", nonsensical in
	// both shipped languages. cmd.addpoints_done_negative says "removed"
	// instead, and takes the absolute value so the number itself reads
	// naturally too ("[ 20 ] removed", not "[ -20 ] removed").
	doneKey, displayAmount := "cmd.addpoints_done", amount
	if amount < 0 {
		doneKey, displayAmount = "cmd.addpoints_done_negative", -amount
	}
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, TargetID: targetID, Action: "addpoints",
		Reason: strconv.Itoa(amount),
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, doneKey, displayAmount, locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID))))
}
