package cmdhandler

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// botAdminSource marks a group_admins record as manually granted rather
// than derived from Telegram's own admin list — syncAdminsFromTelegram
// (adminreload.go) checks this exact value to protect these records from
// being wiped out by its own live-Telegram reconciliation, since a bot
// admin created here is, by definition, never going to show up in
// getChatAdministrators.
const botAdminSource = "manual"

// handleBotAdminCommand grants the resolved target full bot-command
// permissions (FullPermissions, same tier as a real Telegram creator)
// without touching Telegram's own admin status at all — added 2026-08-18
// at explicit user request: "می‌خواهیم بتوانیم ادمین داخل ربات باشیم بدون
// این‌که ادمین تلگرام گروه باشیم." A group's real owner/creator (who
// already syncs in with FullPermissions automatically, see
// syncAdminsFromTelegram) is always able to grant this — no separate
// bootstrap path needed.
func (h *Handler) handleBotAdminCommand(ctx context.Context, event models.CommandEvent) {
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil {
		h.log.Warn("botadmin: cannot resolve target", logger.Error(err))
		h.replyAndCleanup(ctx, event, targetNotFoundText(h.langFor(ctx, event.ChatID)))
		return
	}

	lang := h.langFor(ctx, event.ChatID)
	if _, err := h.settings.AddAdmin(ctx, event.ChatID, groupsettings.Admin{
		UserID:      targetID,
		Permissions: groupsettings.FullPermissions,
		Source:      botAdminSource,
	}); err != nil {
		h.log.Error("botadmin: AddAdmin failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	if err := h.auditOrLog(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, TargetID: targetID, ActorID: event.UserID, Action: "botadmin",
		Reason:   fmt.Sprintf("granted bot-only admin permissions by admin:%d", event.UserID),
		Metadata: map[string]any{"producer": producerManual},
	}); err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}

	reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.botadmin_done", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)))}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)
	h.cleanupCommandMessage(ctx, event)

}

// handleRemoveBotAdminCommand revokes whatever admin record the target
// has in group_admins — same as /reloadadmins would do to a demoted
// Telegram admin, just triggered manually and without requiring the
// target to have ever been a Telegram admin at all.
func (h *Handler) handleRemoveBotAdminCommand(ctx context.Context, event models.CommandEvent) {
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil {
		h.log.Warn("removebotadmin: cannot resolve target", logger.Error(err))
		h.replyAndCleanup(ctx, event, targetNotFoundText(h.langFor(ctx, event.ChatID)))
		return
	}

	lang := h.langFor(ctx, event.ChatID)
	// The creator's record is never removed (fix-COURT.md §1.2), and
	// unknown standing refuses (fail-closed). Removing a fellow
	// admin's record is step one of the two-step route and stays
	// available to an authorized actor.
	immune, kind, err := h.checkTargetImmunity(ctx, event.ChatID, targetID)
	if err != nil {
		h.auditRefusal(ctx, event.ChatID, event.UserID, targetID, "removebotadmin", producerManual, "", true)
		h.replyAndCleanup(ctx, event, immunityRefusalText(lang, "", true))
		return
	}
	if immune && kind == immunityCreator {
		h.auditRefusal(ctx, event.ChatID, event.UserID, targetID, "removebotadmin", producerManual, kind, false)
		h.replyAndCleanup(ctx, event, immunityRefusalText(lang, kind, false))
		return
	}
	if _, err := h.settings.RemoveAdmin(ctx, event.ChatID, targetID); err != nil {
		h.log.Error("removebotadmin: RemoveAdmin failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	if err := h.auditOrLog(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, TargetID: targetID, ActorID: event.UserID, Action: "removebotadmin",
		Reason:   fmt.Sprintf("bot admin permissions removed by admin:%d", event.UserID),
		Metadata: map[string]any{"producer": producerManual},
	}); err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}

	reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.removebotadmin_done", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)))}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)
	h.cleanupCommandMessage(ctx, event)

}
