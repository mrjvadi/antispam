package cmdhandler

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// defaultEmergencyDurationSecs is /underattack's system-default duration
// (plan 008 §9.4) when neither the group's own
// Settings.EmergencyDefaultDurationSecs nor an explicit command argument is
// given.
const defaultEmergencyDurationSecs = 30 * 60

// handleUnderAttackCommand activates Emergency/Under-Attack mode
// (plan 008 §9.4) — Redis-TTL-driven runtime state (see
// shared/redisstore.SetEmergencyActive), with a scheduled notification for
// when it naturally expires. A group already in emergency mode is left
// alone rather than restarted, so a second /underattack can't quietly
// shorten an admin's earlier, longer activation.
func (h *Handler) handleUnderAttackCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	if h.redis == nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.underattack_failed"))
		return
	}

	if active, remaining, err := h.redis.EmergencyStatus(ctx, event.ChatID); err == nil && active {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.underattack_already", int(remaining.Minutes())+1))
		return
	}

	// Found live 2026-09-06: an explicit "0"/negative duration argument
	// used to just silently fall through to the default below (arg > 0
	// was already false for both) with no feedback at all — an admin who
	// typed "قرنطینه -5" expecting something specific got the plain
	// default with no indication their number did nothing.
	trimmedArgs := strings.ToLower(strings.TrimSpace(event.Args))
	if explicitNonPositiveDuration(trimmedArgs) {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.invalid_duration"))
		return
	}

	durationSecs := defaultEmergencyDurationSecs
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil && snap.Settings.EmergencyDefaultDurationSecs != nil {
		durationSecs = *snap.Settings.EmergencyDefaultDurationSecs
	}
	if arg := parseDuration(trimmedArgs); arg > 0 {
		durationSecs = arg
	}

	if err := h.redis.SetEmergencyActive(ctx, event.ChatID, time.Duration(durationSecs)*time.Second); err != nil {
		h.log.Error("underattack: failed to activate", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.underattack_failed"))
		return
	}

	if h.sched != nil {
		task := models.EmergencyExpireTask{GroupID: event.ChatID, Text: locale.T(lang, "cmd.underattack_ended")}
		if err := h.sched.Schedule(ctx, models.TaskTypeEmergencyExpire, task, time.Now().Add(time.Duration(durationSecs)*time.Second)); err != nil {
			h.log.Warn("underattack: schedule expiry failed", logger.Error(err))
		}
	}

	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.underattack_on", durationSecs/60))
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "underattack",
		Reason: fmt.Sprintf("emergency mode activated for %ds", durationSecs),
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}
}

// handleNoAttackCommand deactivates Emergency/Under-Attack mode early —
// the scheduled TaskTypeEmergencyExpire notification checks current Redis
// state before firing, so it recognizes this early exit and skips sending
// a stale duplicate "ended" message.
func (h *Handler) handleNoAttackCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	if h.redis == nil {
		return
	}
	active, _, err := h.redis.EmergencyStatus(ctx, event.ChatID)
	if err != nil || !active {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.noattack_not_active"))
		return
	}
	_ = h.redis.ClearEmergencyActive(ctx, event.ChatID)
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.noattack_done"))
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "noattack",
		Reason: "emergency mode deactivated manually",
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}
}

// handleVerifyStatsCommand backs /verifystats (plan 008 §9.2) — a plain
// global count, since a global verification record isn't scoped to any
// one group.
func (h *Handler) handleVerifyStatsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	var n int64
	if h.pg != nil {
		var err error
		n, err = h.pg.CountVerified(ctx)
		if err != nil {
			h.log.Warn("verifystats: query failed", logger.Error(err))
			n = 0
		}
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.verifystats_result", n))
}

// handleUnverifyCommand revokes a user's global verification (plan 008
// §9.2's "مدیر بتواند verification را revoke کند") — a Postgres-only
// mutation, never a Telegram action, so it's dispatched explicitly rather
// than through mapCommandToAction's action-mapping table.
func (h *Handler) handleUnverifyCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil || targetID == 0 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.unverify_usage"))
		return
	}
	if h.pg == nil {
		return
	}
	if err := h.pg.RevokeVerification(ctx, targetID, event.UserID); err != nil {
		h.log.Error("unverify: failed", logger.Error(err))
		return
	}
	if h.redis != nil {
		// events-manager's isGloballyVerified (emergency.go) caches
		// pgstore.IsVerified for up to verifiedCacheTTL; invalidate here so
		// a freshly-revoked user isn't waved through a captcha they should
		// now see again for the rest of that window.
		if err := h.redis.ClearVerifiedCache(ctx, targetID); err != nil {
			h.log.Warn("unverify: clear verified cache failed", logger.Error(err), logger.Int64("user_id", targetID))
		}
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.unverify_done", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID))))
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, TargetID: targetID, Action: "unverify",
		Reason: "global verification revoked",
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}
}
