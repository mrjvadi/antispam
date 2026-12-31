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

// handleVIPCommand implements /addvip and /removevip (plan 089 Phase 2,
// DigiAnti's اعضای ویژه) — mirrors handleExemptCommand exactly; VIP is a
// deliberately separate immunity list from Exempt (see
// groupsettings.VIPEntry's own doc comment for why), not an alias of it.
func (h *Handler) handleVIPCommand(ctx context.Context, event models.CommandEvent, add bool) {
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil {
		h.log.Warn("vip: cannot resolve target", logger.Error(err), logger.Int64("group_id", event.ChatID))
		h.replyAndCleanup(ctx, event, targetNotFoundText(h.langFor(ctx, event.ChatID)))
		return
	}

	lang := h.langFor(ctx, event.ChatID)

	var confirmKey string
	if add {
		reason := strings.TrimSpace(event.Args)
		if event.TargetID == 0 {
			// No reply — the first token was the target, not part of the reason.
			fields := strings.Fields(reason)
			if len(fields) > 1 {
				reason = strings.TrimSpace(strings.Join(fields[1:], " "))
			} else {
				reason = ""
			}
		}
		// Time-limited VIP (plan 089 Phase 2 continued, DigiAnti's own
		// "تنظیم ویژه X Y"): the same "if the trailing text parses as a
		// duration, it's a duration, not free-text" convention this
		// codebase already uses for /ban's own optional duration argument.
		// A reason that happens to look like a duration is the accepted
		// trade-off — same one /ban already makes.
		var durationSecs int
		if d := parseDuration(strings.ToLower(reason)); d > 0 {
			durationSecs = d
			reason = ""
		}
		if _, err := h.settings.AddVIP(ctx, event.ChatID, targetID, event.UserID, reason); err != nil {
			h.log.Error("addvip: failed to save", logger.Error(err))
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
			return
		}
		expiryNote := ""
		if durationSecs > 0 {
			if h.sched == nil {
				expiryNote = "expiry_not_scheduled"
			} else {
				task := models.VIPExpireTask{GroupID: event.ChatID, UserID: targetID}
				if err := h.sched.Schedule(ctx, models.TaskTypeVIPExpire, task, time.Now().Add(time.Duration(durationSecs)*time.Second)); err != nil {
					// Never silently permanent: the admin is told the
					// expiry could not be scheduled (court category 3).
					h.log.Warn("addvip: failed to schedule expiry", logger.Error(err), logger.Int64("group_id", event.ChatID), logger.Int64("user_id", targetID))
					expiryNote = "expiry_schedule_failed"
				}
			}
		}
		if err := h.auditOrLog(ctx, pgstore.AuditEntry{
			GroupID: event.ChatID, TargetID: targetID, ActorID: event.UserID, Action: "vip_add",
			Reason:   fmt.Sprintf("VIP granted: %s %s", reason, expiryNote),
			Metadata: map[string]any{"producer": producerManual, "duration_seconds": durationSecs, "expiry": expiryNote},
		}); err != nil {
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
			return
		}
		confirmKey = "cmd.addvip_confirm"
		if expiryNote != "" {
			confirm := models.ActionRequest{
				GroupID: event.ChatID, Action: models.ActionSendMessage,
				Reason: locale.T(lang, confirmKey, locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID))) +
					"\nهشدار: زمان‌بندی پایان عضویت ویژه انجام نشد؛ عضویت ویژه تا برداشتن دستی برقرار می‌ماند.",
			}
			h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)
			h.cleanupCommandMessage(ctx, event)
			return
		}
	} else {
		present, err := h.immunityListPresent(ctx, event.ChatID, targetID, immunityVIP)
		if err != nil {
			h.log.Error("removevip: presence check failed", logger.Error(err))
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
			return
		}
		if !present {
			h.replyAndCleanup(ctx, event, notOnListText(lang, immunityVIP))
			return
		}
		if _, err := h.settings.RemoveVIP(ctx, event.ChatID, targetID); err != nil {
			h.log.Error("removevip: failed to remove", logger.Error(err))
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
			return
		}
		if err := h.auditOrLog(ctx, pgstore.AuditEntry{
			GroupID: event.ChatID, TargetID: targetID, ActorID: event.UserID, Action: "vip_remove",
			Reason:   "VIP removed (step one of the two-step route)",
			Metadata: map[string]any{"producer": producerManual},
		}); err != nil {
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
			return
		}
		confirmKey = "cmd.removevip_confirm"
	}

	confirm := models.ActionRequest{
		GroupID: event.ChatID,
		Action:  models.ActionSendMessage,
		Reason:  locale.T(lang, confirmKey, locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID))),
	}
	h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)

	cleanup := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}

// handleClearVIPsCommand implements /clearvips (plan 089 Phase 2 continued,
// DigiAnti's پاکسازی ویژه‌ها) — revokes every user's VIP status in the
// group at once, distinct from /removevip's single-target removal.
func (h *Handler) handleClearVIPsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	snap, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.log.Error("clearvips: snapshot failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	count := len(snap.Settings.VIPs)
	if _, err := h.settings.ClearVIPs(ctx, event.ChatID); err != nil {
		h.log.Error("clearvips: failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	if err := h.auditOrLog(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "vip_clear",
		Reason:   fmt.Sprintf("cleared %d VIPs", count),
		Metadata: map[string]any{"producer": producerManual, "count": count},
	}); err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}

	confirm := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.clearvips_done", count)}
	h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)

	cleanup := models.ActionRequest{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "command message cleanup"}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}
