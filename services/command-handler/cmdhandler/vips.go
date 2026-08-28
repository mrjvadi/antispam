package cmdhandler

import (
	"context"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// handleVIPCommand implements /addvip and /removevip (plan 089 Phase 2,
// DigiAnti's اعضای ویژه) — mirrors handleExemptCommand exactly; VIP is a
// deliberately separate immunity list from Exempt (see
// groupsettings.VIPEntry's own doc comment for why), not an alias of it.
func (h *Handler) handleVIPCommand(ctx context.Context, event models.CommandEvent, add bool) {
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil {
		h.log.Warn("vip: cannot resolve target", logger.Error(err), logger.Int64("group_id", event.ChatID))
		return
	}

	lang := locale.DefaultLang
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		lang = locale.Lang(snap.Settings.Language)
	}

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
			return
		}
		if durationSecs > 0 && h.sched != nil {
			task := models.VIPExpireTask{GroupID: event.ChatID, UserID: targetID}
			if err := h.sched.Schedule(ctx, models.TaskTypeVIPExpire, task, time.Now().Add(time.Duration(durationSecs)*time.Second)); err != nil {
				h.log.Warn("addvip: failed to schedule expiry", logger.Error(err), logger.Int64("group_id", event.ChatID), logger.Int64("user_id", targetID))
			}
		}
		confirmKey = "cmd.addvip_confirm"
	} else {
		if _, err := h.settings.RemoveVIP(ctx, event.ChatID, targetID); err != nil {
			h.log.Error("removevip: failed to remove", logger.Error(err))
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
	lang := locale.DefaultLang
	snap, err := h.settings.Get(ctx, event.ChatID)
	count := 0
	if err == nil {
		lang = locale.Lang(snap.Settings.Language)
		count = len(snap.Settings.VIPs)
	}
	if _, err := h.settings.ClearVIPs(ctx, event.ChatID); err != nil {
		h.log.Error("clearvips: failed", logger.Error(err))
		return
	}

	confirm := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.clearvips_done", count)}
	h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)

	cleanup := models.ActionRequest{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "command message cleanup"}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}
