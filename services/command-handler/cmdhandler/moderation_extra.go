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
	id, err := commands.ParseInt(first, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// handleDeleteCommand deletes resolveDeleteTargetMessageID's result, or —
// when given a bare number and no reply — the last N messages.
//
// «حذف ۱۰» previously resolved to "delete the message whose id is 10", which
// in a group of any age is a message from its first minutes and almost
// certainly already gone: the command looked like it did nothing (reported
// 2026-08-22). Deleting the last N is what the number is for.
//
// A bare number with no reply is now ALWAYS a count, with no upper bound
// (2026-08-31 explicit user request, superseding the previous "small
// number = count, large number = raw message id" split from the
// 2026-08-22 fix above — see this file's own git history for that
// reasoning if it's ever worth revisiting): handlePurgeCommand already
// handles any size correctly on its own — up to maxPurgeMessages via the
// Bot API, above it delegated whole to the userbot account, which has no
// equivalent single-call cap. The tradeoff this accepts: deleting a
// specific old message by its raw numeric id with no reply is no longer
// possible — reply to that message instead, which resolveDeleteTargetMessageID
// below still handles exactly as before.
func (h *Handler) handleDeleteCommand(ctx context.Context, event models.CommandEvent) error {
	if event.ReplyToID == 0 {
		if n, err := commands.Atoi(strings.TrimSpace(event.Args)); err == nil && n > 0 {
			// Same range purge computes, and the same batching, capping,
			// userbot delegation, and audit trail — this is purge with a
			// different name, so it goes through purge rather than growing
			// a second implementation.
			return h.handlePurgeCommand(ctx, event, false)
		}
	} else if n, err := commands.Atoi(strings.TrimSpace(event.Args)); err == nil && n > 0 && event.TargetID != 0 {
		// Reply + a count = delete up to N of THAT specific user's own
		// messages (2026-09-09, explicit user request: "حذف ۱۰۰ روی یه
		// ریپلای باید پیام‌های همون شخص رو ۱۰۰ تا پاک کنه" — replying
		// then giving a count should delete that many of the replied-to
		// person's messages, not an id/date range). event.TargetID is
		// already "resolved from reply or @mention" by dispatcher — the
		// exact same field every other target-a-user command already
		// relies on, no new plumbing needed on that side. This has no
		// Bot-API equivalent at all (a bot token can never filter a
		// chat's history by sender), so it only ever works via a real
		// MTProto account already present in the group — see
		// handleDeleteUserMessagesCommand's own doc comment for the
		// no-userbot failure path.
		if n > maxPurgeHardCap {
			h.auditRefusal(ctx, event.ChatID, event.UserID, event.TargetID, "del_user_messages", producerDelete, "over_hard_cap", false)
			lang := h.langFor(ctx, event.ChatID)
			if lang == locale.En {
				h.replyAndCleanup(ctx, event, fmt.Sprintf("Delete refused: %d messages requested, hard cap is %d per invocation.", n, maxPurgeHardCap))
			} else {
				h.replyAndCleanup(ctx, event, fmt.Sprintf("حذف رد شد: %d پیام درخواست شده و سقف سخت هر بار %d پیام است.", n, maxPurgeHardCap))
			}
			return nil
		}
		return h.handleDeleteUserMessagesCommand(ctx, event, n)
	}

	targetMsgID := resolveDeleteTargetMessageID(event.ReplyToID, event.Args)
	if targetMsgID == 0 {
		h.log.Info("del: no reply or valid message id — ignoring", logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		h.replyAndCleanup(ctx, event, targetNotFoundText(h.langFor(ctx, event.ChatID)))
		return nil
	}

	// Immunity gate (fix-COURT.md §1.2): deleting a user's message is
	// punitive. The author is known on the reply path
	// (event.TargetID); an immune author refuses, unknown immunity
	// refuses. A bare numeric id with no known author cannot be
	// verified, so it refuses too rather than deleting blind.
	if event.ReplyToID == 0 || event.TargetID == 0 {
		h.auditRefusal(ctx, event.ChatID, event.UserID, event.TargetID, "del", producerDelete, "author_unknown", true)
		h.replyAndCleanup(ctx, event, immunityRefusalText(h.langFor(ctx, event.ChatID), "", true))
		return nil
	}
	if proceed, kind, unknown := h.gatePunitiveTarget(ctx, event.ChatID, event.UserID, event.TargetID, "del", producerDelete); !proceed {
		h.replyAndCleanup(ctx, event, immunityRefusalText(h.langFor(ctx, event.ChatID), kind, unknown))
		return nil
	}

	req := models.ActionRequest{
		GroupID:    event.ChatID,
		UserID:     event.TargetID,
		MessageID:  targetMsgID,
		Action:     models.ActionDelete,
		Reason:     fmt.Sprintf("cmd:del by admin:%d", event.UserID),
		ActorID:    event.UserID,
		Producer:   producerDelete,
		AuthorID:   event.TargetID,
		DecisionID: fmt.Sprintf("cmd:%d:%d:del", event.ChatID, event.MessageID),
	}
	if err := h.publishChecked(ctx, req); err != nil {
		return fmt.Errorf("publish delete action: %w", err)
	}

	h.cleanupCommandMessage(ctx, event)

	if err := h.writeAudit(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.TargetID,
		ActorID:  event.UserID,
		Action:   "del",
		Reason:   fmt.Sprintf("queued delete of message %d", targetMsgID),
		Metadata: map[string]any{"producer": producerDelete, "outcome": "queued", "message_id": targetMsgID},
	}); err != nil {
		h.log.Error("del: audit write failed", logger.Error(err))
		return fmt.Errorf("del audit: %w", err)
	}
	return nil
}

// handleDeleteUserMessagesCommand implements "reply + count" — delete up
// to limit of the replied-to user's own messages (see handleDeleteCommand's
// call site for the full rationale). This has no Bot-API path at all: no
// Bot-API method can filter a chat's history by sender, only a real
// MTProto account can (userbot-pool's "purge_user" op, backed by
// messages.search — see client.SearchUserMessageIDs' own doc comment). If
// no userbot account is present in this group, this fails outright rather
// than silently falling back to something else, since there is no
// "something else" that could approximate this — deliberately different
// from /purge's own no-userbot behavior (a capped Bot-API range delete
// still makes sense there; a capped Bot-API SENDER-FILTERED delete does
// not exist to fall back to here).
//
// Detached into its own goroutine — same "a real MTProto round trip must
// never risk this command's own ack deadline" reasoning as
// installhelper.go's finishInstallHelper split.
func (h *Handler) handleDeleteUserMessagesCommand(ctx context.Context, event models.CommandEvent, limit int) error {
	// Immunity gate before any bulk delete of this user's messages.
	if proceed, kind, unknown := h.gatePunitiveTarget(ctx, event.ChatID, event.UserID, event.TargetID, "del_user_messages", producerDelete); !proceed {
		h.replyAndCleanup(ctx, event, immunityRefusalText(h.langFor(ctx, event.ChatID), kind, unknown))
		return nil
	}
	lang := h.langFor(ctx, event.ChatID)
	go h.finishDeleteUserMessages(ctx, event, lang, limit)
	return nil
}

func (h *Handler) finishDeleteUserMessages(ctx context.Context, event models.CommandEvent, lang locale.Lang, limit int) {
	present, err := h.pg.UserbotPresentInGroup(ctx, event.ChatID)
	if err != nil {
		h.log.Warn("del: userbot presence check failed — attempting anyway", logger.Error(err), logger.Int64("group_id", event.ChatID))
		present = true
	}
	if !present {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.del_user_no_userbot"))
		return
	}

	slot, err := h.resolveHelperSlot(ctx)
	if err != nil {
		h.log.Warn("del: resolving helper account failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.del_user_no_userbot"))
		return
	}

	payload := map[string]any{"chat_id": event.ChatID, "user_id": event.TargetID, "limit": limit}
	// purge_user is behind the agent's final gate (identity + chat
	// allowlist + dry-run + target immunity + audit): name this
	// command's caller, actor, reason and decision explicitly.
	identity := userbotagent.Identity{
		Caller:     producerDelete,
		ActorID:    event.UserID,
		Reason:     fmt.Sprintf("cmd:del user messages by admin:%d", event.UserID),
		DecisionID: fmt.Sprintf("cmd:%d:%d:del", event.ChatID, event.MessageID),
	}
	respPayload, err := userbotagent.CallAs(ctx, h.js, slot, "purge_user", payload, identity, userbotJoinTimeout)
	if err != nil {
		h.log.Warn("del: purge_user failed", logger.Error(err), logger.Int64("group_id", event.ChatID), logger.Int64("target_id", event.TargetID))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.del_user_failed"))
		return
	}
	var resp struct {
		Deleted int `json:"deleted"`
	}
	if jsonErr := json.Unmarshal(respPayload, &resp); jsonErr != nil {
		h.log.Warn("del: parsing purge_user response failed", logger.Error(jsonErr), logger.Int64("group_id", event.ChatID))
	}

	h.cleanupCommandMessage(ctx, event)
	auditErr := h.writeAudit(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.TargetID,
		ActorID:  event.UserID,
		Action:   "del",
		Reason:   fmt.Sprintf("deleted %d of target's own messages (requested up to %d)", resp.Deleted, limit),
		Metadata: map[string]any{"producer": producerDelete, "outcome": "deleted", "count": resp.Deleted, "requested": limit},
	})
	text := locale.T(lang, "cmd.del_user_done", resp.Deleted, locale.Mention(event.TargetID, h.userLabel(ctx, event.ChatID, event.TargetID)))
	if auditErr != nil {
		h.log.Error("del: audit write failed", logger.Error(auditErr))
		text += "\nهشدار: رکورد حسابرسی این اقدام نوشته نشد."
	}
	h.replyAndCleanup(ctx, event, text)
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

	_ = h.auditOrLog(ctx, pgstore.AuditEntry{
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
	_ = h.auditOrLog(ctx, pgstore.AuditEntry{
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
	warnLimit := 3
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		lang = locale.Lang(snap.Settings.Language)
		if snap.Settings.WarnLimit > 0 {
			warnLimit = snap.Settings.WarnLimit
		}
	}

	newCount, removed, err := h.pg.RemoveLatestWarn(ctx, event.ChatID, targetID)
	if err != nil {
		return fmt.Errorf("RemoveLatestWarn: %w", err)
	}

	text := locale.T(lang, "cmd.unwarn_none")
	if removed {
		// warnLimit added 2026-08-28 alongside newCount to match warn_notice's
		// own "[ X/Y ]" shape (a user-supplied reference style) — cmd.unwarn_done
		// used to show only the remaining count with no limit for context.
		text = locale.T(lang, "cmd.unwarn_done", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)), newCount, warnLimit)
	}
	reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)

	h.cleanupCommandMessage(ctx, event)

	if removed {
		_ = h.auditOrLog(ctx, pgstore.AuditEntry{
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
