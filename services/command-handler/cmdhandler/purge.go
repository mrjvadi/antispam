package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// maxPurgeMessages caps a single /purge or /spurge invocation — the Bot
// API's own deleteMessages limit is 100/call, and plan 008 §8.1 explicitly
// requires a safe batch cap regardless (an admin fat-fingering a reply to
// a message from days ago should never trigger an unbounded bulk-delete).
const maxPurgeMessages = 100

// resolvePurgeMessageIDs computes /purge's target range: reply-based
// (everything from the replied-to message through the command itself,
// inclusive) or count-based ("/purge N" — the N messages immediately
// before the command plus the command itself), always capped at
// maxPurgeMessages. Returns nil when there's nothing valid to delete.
func resolvePurgeMessageIDs(commandMessageID, replyToID int64, args string) []int64 {
	end := commandMessageID // always includes the /purge command's own message
	var start int64
	if replyToID != 0 {
		start = replyToID
	} else {
		n, err := commands.Atoi(strings.TrimSpace(args))
		if err != nil || n <= 0 {
			return nil
		}
		start = commandMessageID - int64(n)
	}
	if start <= 0 || start > end {
		return nil
	}
	if end-start+1 > maxPurgeMessages {
		start = end - maxPurgeMessages + 1
	}

	ids := make([]int64, 0, end-start+1)
	for id := start; id <= end; id++ {
		ids = append(ids, id)
	}
	return ids
}

// handlePurgeCommand implements both /purge and /spurge — silent suppresses
// the "N پیام حذف شد" confirmation (Rose's own purge/spurge distinction).
// action-worker remains the only Telegram executor (plan 008 §8.1): this
// handler only computes which message ids to delete and publishes one
// ActionPurge request for the whole range, plus a single audit summary —
// not one row per deleted message.
func (h *Handler) handlePurgeCommand(ctx context.Context, event models.CommandEvent, silent bool) error {
	ids := resolvePurgeMessageIDs(event.MessageID, event.ReplyToID, event.Args)
	if len(ids) == 0 {
		// Info, not Debug — this project's default LOG_LEVEL is Info, so a
		// Debug-only line here left no visible trace unless LOG_LEVEL=debug
		// was explicitly set.
		h.log.Info("purge: nothing to delete — no reply or valid count", logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		return nil
	}

	req := models.ActionRequest{
		GroupID:        event.ChatID,
		Action:         models.ActionPurge,
		MessageIDs:     ids,
		Reason:         fmt.Sprintf("cmd:purge by admin:%d", event.UserID),
		IdempotencyKey: fmt.Sprintf("purge:%d:%d-%d", event.ChatID, ids[0], ids[len(ids)-1]),
	}
	if err := h.pub.Publish(ctx, req.ActionSubject(), req); err != nil {
		return fmt.Errorf("publish purge action: %w", err)
	}

	if !silent {
		lang := locale.DefaultLang
		if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
			lang = locale.Lang(snap.Settings.Language)
		}
		confirm := models.ActionRequest{
			GroupID: event.ChatID,
			Action:  models.ActionSendMessage,
			Reason:  locale.T(lang, "cmd.purge_done", len(ids)),
		}
		h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)
	}

	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.TargetID,
		ActorID:  event.UserID,
		Action:   "purge",
		Reason:   fmt.Sprintf("deleted %d messages (%d-%d)", len(ids), ids[0], ids[len(ids)-1]),
		Metadata: map[string]any{"count": len(ids), "silent": silent},
	})
	return nil
}
