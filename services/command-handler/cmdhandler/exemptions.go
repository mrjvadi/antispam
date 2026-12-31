package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// handleExemptCommand implements /exempt (معاف) and /unexempt — Rose's
// Approvals / DigiAnti's معاف list (phase 3G): a trust tier lighter than
// admin that makes a user immune to message-analyzer's automated Rule
// Engine actions, without granting any actual moderation power. Mirrors
// handleSetTitleCommand's shape exactly (self-contained resolveTarget call,
// own reason/args stripping, confirm-then-cleanup publish pair).
func (h *Handler) handleExemptCommand(ctx context.Context, event models.CommandEvent, exempt bool) {
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil {
		h.log.Warn("exempt: cannot resolve target", logger.Error(err), logger.Int64("group_id", event.ChatID))
		h.replyAndCleanup(ctx, event, targetNotFoundText(h.langFor(ctx, event.ChatID)))
		return
	}

	lang := h.langFor(ctx, event.ChatID)

	var confirmKey string
	if exempt {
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
		if _, err := h.settings.AddExemption(ctx, event.ChatID, targetID, event.UserID, reason); err != nil {
			h.log.Error("exempt: failed to save", logger.Error(err))
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
			return
		}
		if err := h.auditOrLog(ctx, pgstore.AuditEntry{
			GroupID: event.ChatID, TargetID: targetID, ActorID: event.UserID, Action: "exempt_add",
			Reason:   fmt.Sprintf("exemption granted: %s", reason),
			Metadata: map[string]any{"producer": producerManual},
		}); err != nil {
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
			return
		}
		confirmKey = "cmd.exempt_confirm"
	} else {
		present, err := h.immunityListPresent(ctx, event.ChatID, targetID, immunityExempt)
		if err != nil {
			h.log.Error("unexempt: presence check failed", logger.Error(err))
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
			return
		}
		if !present {
			h.replyAndCleanup(ctx, event, notOnListText(lang, immunityExempt))
			return
		}
		if _, err := h.settings.RemoveExemption(ctx, event.ChatID, targetID); err != nil {
			h.log.Error("unexempt: failed to remove", logger.Error(err))
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
			return
		}
		if err := h.auditOrLog(ctx, pgstore.AuditEntry{
			GroupID: event.ChatID, TargetID: targetID, ActorID: event.UserID, Action: "exempt_remove",
			Reason:   "exemption removed (step one of the two-step route)",
			Metadata: map[string]any{"producer": producerManual},
		}); err != nil {
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
			return
		}
		confirmKey = "cmd.unexempt_confirm"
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
