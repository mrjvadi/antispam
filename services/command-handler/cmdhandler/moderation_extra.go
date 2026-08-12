package cmdhandler

import (
	"context"
	"fmt"
	"strconv"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// resolveDeleteTargetMessageID picks /del's real target: the replied-to
// message, or an explicit numeric message-id argument (e.g. "/del 12345")
// — never the /del command's own message id. That distinction was the
// actual bug (plan 008 §5.3): command-handler used to publish ActionDelete
// with the /del message's own id, so /del could never delete anything but
// its own invocation. Returns 0 (no-op) when neither is present.
func resolveDeleteTargetMessageID(replyToID int64, args string) int64 {
	if replyToID != 0 {
		return replyToID
	}
	var first string
	if _, err := fmt.Sscanf(args, "%s", &first); err != nil {
		return 0
	}
	id, err := strconv.ParseInt(first, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// handleDeleteCommand deletes resolveDeleteTargetMessageID's result.
// No-ops silently, matching resolveTarget's existing "can't find a target"
// convention elsewhere in this file, when there's nothing to delete.
func (h *Handler) handleDeleteCommand(ctx context.Context, event models.CommandEvent) error {
	targetMsgID := resolveDeleteTargetMessageID(event.ReplyToID, event.Args)
	if targetMsgID == 0 {
		// Info, not Debug: this project's default LOG_LEVEL is Info (see
		// shared/logger.New), so a Debug-only line here was invisible to an
		// operator unless LOG_LEVEL=debug was explicitly set — a silent
		// no-op that left no visible trace at all in a normal run.
		h.log.Info("del: no reply or valid message id — ignoring", logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		return nil
	}

	req := models.ActionRequest{
		GroupID:   event.ChatID,
		MessageID: targetMsgID,
		Action:    models.ActionDelete,
		Reason:    fmt.Sprintf("cmd:del by admin:%d", event.UserID),
	}
	if err := h.pub.Publish(ctx, req.ActionSubject(), req); err != nil {
		return fmt.Errorf("publish delete action: %w", err)
	}

	h.cleanupCommandMessage(ctx, event)

	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.TargetID,
		ActorID:  event.UserID,
		Action:   "del",
		Reason:   fmt.Sprintf("deleted message %d", targetMsgID),
	})
	return nil
}

// handlePinCommand pins the replied-to message — /pin always requires a
// reply; there is no "pin the most recent message" fallback (unlike
// /unpin's unpin-all fallback below, which matches Rose's own convention).
func (h *Handler) handlePinCommand(ctx context.Context, event models.CommandEvent) error {
	if event.ReplyToID == 0 {
		// Info, not Debug — see handleDeleteCommand's identical rationale above.
		h.log.Info("pin: no reply — ignoring", logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		return nil
	}

	req := models.ActionRequest{
		GroupID:   event.ChatID,
		MessageID: event.ReplyToID,
		Action:    models.ActionPin,
		Reason:    fmt.Sprintf("cmd:pin by admin:%d", event.UserID),
	}
	if err := h.pub.Publish(ctx, req.ActionSubject(), req); err != nil {
		return fmt.Errorf("publish pin action: %w", err)
	}

	lang := h.langFor(ctx, event.ChatID)
	confirm := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.mod_pin_done")}
	h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)

	h.cleanupCommandMessage(ctx, event)

	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.TargetID,
		ActorID:  event.UserID,
		Action:   "pin",
		Reason:   fmt.Sprintf("pinned message %d", event.ReplyToID),
	})
	return nil
}

// handleUnpinCommand unpins the replied-to message, or every pinned
// message in the group when there's no reply — Rose's own /unpin
// convention for the no-target case (see action-worker's execute()).
func (h *Handler) handleUnpinCommand(ctx context.Context, event models.CommandEvent) error {
	req := models.ActionRequest{
		GroupID:   event.ChatID,
		MessageID: event.ReplyToID, // 0 == unpin all
		Action:    models.ActionUnpin,
		Reason:    fmt.Sprintf("cmd:unpin by admin:%d", event.UserID),
	}
	if err := h.pub.Publish(ctx, req.ActionSubject(), req); err != nil {
		return fmt.Errorf("publish unpin action: %w", err)
	}

	lang := h.langFor(ctx, event.ChatID)
	confirm := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.mod_unpin_done")}
	h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)

	h.cleanupCommandMessage(ctx, event)

	reason := "unpinned all messages"
	if event.ReplyToID != 0 {
		reason = fmt.Sprintf("unpinned message %d", event.ReplyToID)
	}
	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.TargetID,
		ActorID:  event.UserID,
		Action:   "unpin",
		Reason:   reason,
	})
	return nil
}

// handleUnwarnCommand removes the target's single most recent warn (see
// pgstore.RemoveLatestWarn) and replies with the outcome.
func (h *Handler) handleUnwarnCommand(ctx context.Context, event models.CommandEvent) error {
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil {
		h.log.Warn("unwarn: cannot resolve target", logger.Error(err))
		return nil
	}

	lang := locale.DefaultLang
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		lang = locale.Lang(snap.Settings.Language)
	}

	newCount, removed, err := h.pg.RemoveLatestWarn(ctx, event.ChatID, targetID)
	if err != nil {
		return fmt.Errorf("RemoveLatestWarn: %w", err)
	}

	text := locale.T(lang, "cmd.unwarn_none")
	if removed {
		text = locale.T(lang, "cmd.unwarn_done", newCount, targetID)
	}
	reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)

	h.cleanupCommandMessage(ctx, event)

	if removed {
		_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
			GroupID:  event.ChatID,
			TargetID: targetID,
			ActorID:  event.UserID,
			Action:   "unwarn",
			Reason:   "removed most recent warn",
			Metadata: map[string]any{"new_warn_count": newCount},
		})
	}
	return nil
}

// cleanupCommandMessage deletes the /command invocation itself — the same
// fire-and-forget cleanup every command handler in this package publishes,
// factored out since it's now duplicated across five call sites.
func (h *Handler) cleanupCommandMessage(ctx context.Context, event models.CommandEvent) {
	cleanup := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}
