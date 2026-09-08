package cmdhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/userbotagent"
)

// maxPurgeMessages caps a single /purge or /spurge invocation THROUGH THE
// BOT API PATH — that API's own deleteMessages limit is 100/call, and
// plan 008 §8.1 explicitly requires a safe batch cap regardless (an admin
// fat-fingering a reply to a message from days ago should never trigger
// an unbounded bulk-delete via the bot). A request larger than this no
// longer gets silently truncated to 100 (2026-08-31 explicit user
// request) — see handlePurgeCommand: it's delegated whole to the userbot
// account instead, which has no equivalent single-call cap forcing a
// truncation.
const maxPurgeMessages = 100

// resolvePurgeRange computes /purge's target range — reply-based
// (everything from the replied-to message through the command itself,
// inclusive) or count-based ("/purge N" — the N messages immediately
// before the command plus the command itself) — uncapped. ok is false
// when there's nothing valid to delete at all (no reply, no valid count).
func resolvePurgeRange(commandMessageID, replyToID int64, args string) (start, end int64, ok bool) {
	end = commandMessageID // always includes the /purge command's own message
	if replyToID != 0 {
		start = replyToID
	} else {
		n, err := commands.Atoi(strings.TrimSpace(args))
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		start = commandMessageID - int64(n)
	}
	if start <= 0 || start > end {
		return 0, 0, false
	}
	return start, end, true
}

func idRange(start, end int64) []int64 {
	ids := make([]int64, 0, end-start+1)
	for id := start; id <= end; id++ {
		ids = append(ids, id)
	}
	return ids
}

// resolvePurgeMessageIDs is resolvePurgeRange's original, pre-2026-08-31
// contract, kept as a thin wrapper (still exercised directly by
// purge_test.go/publiccommands_test.go): the same range, but capped at
// maxPurgeMessages and expanded to the full id list — i.e. exactly what
// the Bot-API path (still the fallback, and still the ONLY path for any
// request already at or under the cap) has always used.
func resolvePurgeMessageIDs(commandMessageID, replyToID int64, args string) []int64 {
	start, end, ok := resolvePurgeRange(commandMessageID, replyToID, args)
	if !ok {
		return nil
	}
	if end-start+1 > maxPurgeMessages {
		start = end - maxPurgeMessages + 1
	}
	return idRange(start, end)
}

// handlePurgeCommand implements both /purge and /spurge — silent suppresses
// the "N پیام حذف شد" confirmation (Rose's own purge/spurge distinction).
//
// Two execution paths, chosen by the requested count (2026-08-31 explicit
// user request): up to maxPurgeMessages goes through action-worker/the Bot
// API exactly as before (plan 008 §8.1 — the only Telegram executor for
// this size); anything larger is delegated whole to the userbot account
// (services/userbot-pool's "delete_messages" agent op), which has no
// equivalent single-call cap forcing a truncation — falling back to the
// capped Bot-API path if that delegation itself fails for any reason
// (account not in this group, rate-limited, etc.), so a purge never just
// silently does nothing because the fast path was unavailable.
func (h *Handler) handlePurgeCommand(ctx context.Context, event models.CommandEvent, silent bool) error {
	start, end, ok := resolvePurgeRange(event.MessageID, event.ReplyToID, event.Args)
	if !ok {
		// Info, not Debug — this project's default LOG_LEVEL is Info, so a
		// Debug-only line here left no visible trace unless LOG_LEVEL=debug
		// was explicitly set.
		h.log.Info("purge: nothing to delete — no reply or valid count", logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		return nil
	}
	rawCount := end - start + 1

	// noUserbotNote is only set when a large purge fell back to the capped
	// Bot-API path SPECIFICALLY because no userbot account is present in
	// this group at all (2026-08-31 explicit user request) — every other
	// fallback reason (present but the call itself failed — rate-limited,
	// transient NATS/MTProto error) stays exactly as before: a silent
	// fallback with only the existing log warning, no user-facing note.
	noUserbotNote := false
	if rawCount > maxPurgeMessages {
		present, presErr := h.pg.UserbotPresentInGroup(ctx, event.ChatID)
		if presErr != nil {
			// The presence check itself is just a DB read, unrelated to
			// whether an account is actually there — fail open into the
			// normal "try delegation, fall back silently on error" path
			// rather than wrongly telling the admin "no helper bot" for a
			// transient DB hiccup.
			h.log.Warn("purge: userbot presence check failed — attempting delegation anyway",
				logger.Error(presErr), logger.Int64("group_id", event.ChatID))
			present = true
		}
		if present {
			ids := idRange(start, end)
			deleted, err := h.delegatePurgeToUserbot(ctx, event.ChatID, ids)
			if err == nil {
				h.finishPurge(ctx, event, silent, deleted, start, end, "purge_userbot", false)
				return nil
			}
			h.log.Warn("purge: userbot delegation failed — falling back to the capped Bot-API path",
				logger.Error(err), logger.Int64("group_id", event.ChatID), logger.Int64("requested", rawCount))
		} else {
			h.log.Info("purge: no userbot present in this group — skipping delegation, using the capped Bot-API path",
				logger.Int64("group_id", event.ChatID), logger.Int64("requested", rawCount))
			noUserbotNote = true
		}
		start = end - maxPurgeMessages + 1
	}

	ids := idRange(start, end)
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
	h.finishPurge(ctx, event, silent, len(ids), start, end, "purge", noUserbotNote)
	return nil
}

// delegatePurgeToUserbot asks a "helper"-typed userbot account to delete
// ids directly via MTProto — a single call regardless of count, since
// Client.DeleteMessages (services/userbot-pool) internally chunks into
// Bot-API-sized batches on its own side. Which account handles it is
// resolved dynamically (resolveHelperSlot, installhelper.go) rather than a
// hardcoded slot, since many accounts can now genuinely share type
// "helper"; errNoHelperAccount (no such account exists right now) reaches
// the caller exactly like any other delegation failure, which already
// falls back to the capped Bot-API path on any non-nil error here.
func (h *Handler) delegatePurgeToUserbot(ctx context.Context, chatID int64, ids []int64) (deleted int, err error) {
	slot, err := h.resolveHelperSlot(ctx)
	if err != nil {
		return 0, err
	}
	payload := map[string]any{"chat_id": chatID, "message_ids": ids}
	respPayload, err := userbotagent.Call(ctx, h.js, slot, "delete_messages", payload, userbotCallTimeout)
	if err != nil {
		return 0, err
	}
	var resp struct {
		Deleted int `json:"deleted"`
	}
	if err := json.Unmarshal(respPayload, &resp); err != nil {
		return len(ids), nil // deletion itself succeeded; just couldn't parse the count back
	}
	return resp.Deleted, nil
}

func (h *Handler) finishPurge(ctx context.Context, event models.CommandEvent, silent bool, count int, start, end int64, auditAction string, noUserbotNote bool) {
	if !silent {
		lang := locale.DefaultLang
		if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
			lang = locale.Lang(snap.Settings.Language)
		}
		text := locale.T(lang, "cmd.purge_done", count)
		if noUserbotNote {
			// Explicit user request: don't leave the admin wondering why a
			// large purge only removed 100 messages — say exactly why (no
			// helper bot in this group), not just log it silently.
			text += "\n\n" + locale.T(lang, "cmd.purge_no_userbot_suffix")
		}
		confirm := models.ActionRequest{
			GroupID: event.ChatID,
			Action:  models.ActionSendMessage,
			Reason:  text,
		}
		h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)
	}

	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.TargetID,
		ActorID:  event.UserID,
		Action:   auditAction,
		Reason:   fmt.Sprintf("deleted %d messages (%d-%d)", count, start, end),
		Metadata: map[string]any{"count": count, "silent": silent},
	})
}
