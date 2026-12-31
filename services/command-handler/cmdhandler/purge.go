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

// maxPurgeHardCap is the court's hard ceiling for one purge/delete-
// user-messages invocation (fix-COURT.md category 7): a typo'd count
// or a reply to an ancient message must never bulk-delete unbounded
// history, through the userbot path included. Above the cap the
// command refuses with a clear message and an audit row; the admin
// can purge in bounded batches.
const maxPurgeHardCap = 1000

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
// Immunity shape (fix-INSPECTOR.md P0-3, LAW-ANTISPAM-DETECT-01 /
// DRYRUN-01): a purge range's authors are resolved for EVERY message in
// the range through the userbot agent's gated message_authors op, and
// every immune author's messages are held back — not only the reply
// anchor's. Messages whose author or immunity cannot be verified are
// held back too, never deleted blind; if authors cannot be resolved at
// all (no helper userbot in the group), the purge refuses with a clear
// reason and an audit row instead of sweeping a range that may contain
// VIP/admin/creator messages. A dry-run group refuses outright.
//
// Execution paths, chosen by the surviving count: up to
// maxPurgeMessages is published to action-worker as one ActionPurge
// per author, each carrying that author as AuthorID/UserID plus
// Producer/ActorID/DecisionID — so the final gate re-checks every
// author individually and a legitimate small count purge is no longer
// unknown_blocked for carrying no author at all. Anything larger is
// delegated whole to the userbot agent's delete_messages, which
// re-resolves authors and re-applies the same per-author gate itself;
// if that delegation fails, the capped per-author Bot-API path is the
// fallback. The command's own message is excluded from the range and
// removed as ordinary command cleanup.
func (h *Handler) handlePurgeCommand(ctx context.Context, event models.CommandEvent, silent bool) error {
	start, end, ok := resolvePurgeRange(event.MessageID, event.ReplyToID, event.Args)
	if !ok {
		h.log.Info("purge: nothing to delete — no reply or valid count", logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		// Known admin (passed the gate) is owed the short reason.
		h.replyAndCleanup(ctx, event, targetNotFoundText(h.langFor(ctx, event.ChatID)))
		return nil
	}
	rawCount := end - start + 1
	if rawCount > maxPurgeHardCap {
		h.auditRefusal(ctx, event.ChatID, event.UserID, event.TargetID, "purge", producerPurge, "over_hard_cap", false)
		lang := h.langFor(ctx, event.ChatID)
		if lang == locale.En {
			h.replyAndCleanup(ctx, event, fmt.Sprintf("Purge refused: %d messages requested, hard cap is %d per invocation. Purge in smaller batches.", rawCount, maxPurgeHardCap))
		} else {
			h.replyAndCleanup(ctx, event, fmt.Sprintf("حذف دسته‌ای رد شد: %d پیام درخواست شده و سقف سخت هر بار %d پیام است. در دسته‌های کوچک‌تر حذف کنید.", rawCount, maxPurgeHardCap))
		}
		return nil
	}

	// Dry-run / unknown snapshot: no punitive delete, recorded refusal
	// (the shared manual dry-run gate, immunity.go).
	if proceed, kind, unknown := h.gateDryRun(ctx, event.ChatID, event.UserID, event.TargetID, "purge", producerPurge); !proceed {
		h.replyAndCleanup(ctx, event, immunityRefusalText(h.langFor(ctx, event.ChatID), kind, unknown))
		return nil
	}

	ids := idRange(start, end)
	authors, err := purgeResolveAuthors(h, ctx, event, ids)
	if err != nil {
		// Authors unverifiable: the range may contain immune authors,
		// so nothing is deleted (court safe path), and the admin is
		// told exactly why.
		h.log.Warn("purge: author resolution failed — refusing blind range delete",
			logger.Error(err), logger.Int64("group_id", event.ChatID))
		h.auditRefusal(ctx, event.ChatID, event.UserID, event.TargetID, "purge", producerPurge, "author_unknown", true)
		h.replyAndCleanup(ctx, event, purgeAuthorsUnavailableText(h.langFor(ctx, event.ChatID)))
		return nil
	}

	// Per-author verdicts over every distinct author in the range.
	verdicts := map[int64]bool{} // author -> hold back
	for _, id := range ids {
		if id == event.MessageID {
			continue
		}
		authorID, known := authors[id]
		if !known || authorID == 0 {
			continue // held by filterPurgeByAuthors as author-unknown
		}
		if _, seen := verdicts[authorID]; seen {
			continue
		}
		immune, _, ierr := h.checkTargetImmunity(ctx, event.ChatID, authorID)
		verdicts[authorID] = immune || ierr != nil
	}
	groups, order, remaining, heldBack := filterPurgeByAuthors(ids, authors, verdicts, event.MessageID)
	if len(remaining) == 0 {
		h.auditRefusal(ctx, event.ChatID, event.UserID, event.TargetID, "purge", producerPurge, "held_back_all", false)
		h.replyAndCleanup(ctx, event, immunityRefusalText(h.langFor(ctx, event.ChatID), "", false))
		return nil
	}

	if len(remaining) > maxPurgeMessages {
		deleted, agentHeld, derr := purgeDelegateDelete(h, ctx, event, remaining)
		if derr == nil {
			h.cleanupCommandMessage(ctx, event)
			return h.finishPurge(ctx, event, silent, deleted, heldBack+agentHeld, start, end, "purge_userbot", false, "deleted")
		}
		h.log.Warn("purge: userbot delegation failed — falling back to the capped per-author Bot-API path",
			logger.Error(derr), logger.Int64("group_id", event.ChatID), logger.Int64("requested", rawCount))
		// Fallback keeps the most recent maxPurgeMessages survivors.
		remaining = remaining[len(remaining)-maxPurgeMessages:]
		groups, order, remaining, _ = filterPurgeByAuthors(remaining, authors, verdicts, event.MessageID)
	}

	reqs := buildPurgeRequests(event, groups, order)
	queued := 0
	for _, req := range reqs {
		if err := h.publishChecked(ctx, req); err != nil {
			return fmt.Errorf("publish purge action: %w", err)
		}
		queued += len(req.MessageIDs)
	}
	h.cleanupCommandMessage(ctx, event)
	// Bot-API path: publish acceptance is the result this service can
	// honestly count — the audit row says outcome=queued with the
	// exact id count, not a claimed deletion. The execution outcome
	// is action-worker's record, per author.
	return h.finishPurge(ctx, event, silent, queued, heldBack, start, end, "purge", false, "queued")
}

// filterPurgeByAuthors splits ids into per-author groups of messages
// that may be deleted: the command's own message is excluded (ordinary
// command cleanup removes it), and every message whose author is
// unknown or whose verdict holds them back (immune or immunity
// unknown) is counted in heldBack and excluded.
func filterPurgeByAuthors(ids []int64, authors map[int64]int64, verdicts map[int64]bool, commandMessageID int64) (groups map[int64][]int64, order []int64, remaining []int64, heldBack int) {
	groups = map[int64][]int64{}
	for _, id := range ids {
		if id == commandMessageID {
			continue
		}
		authorID, known := authors[id]
		if !known || authorID == 0 || verdicts[authorID] {
			heldBack++
			continue
		}
		if _, seen := groups[authorID]; !seen {
			order = append(order, authorID)
		}
		groups[authorID] = append(groups[authorID], id)
		remaining = append(remaining, id)
	}
	return groups, order, remaining, heldBack
}

// buildPurgeRequests turns per-author groups into ActionPurge requests
// carrying each author as AuthorID/UserID with producer, actor and
// decision id — the origin/authorship contract action-worker's final
// gate checks per author, so a legitimate count purge with verified
// non-immune authors passes instead of unknown_blocked.
func buildPurgeRequests(event models.CommandEvent, groups map[int64][]int64, order []int64) []models.ActionRequest {
	reqs := make([]models.ActionRequest, 0, len(order))
	for _, authorID := range order {
		ids := groups[authorID]
		if len(ids) == 0 {
			continue
		}
		reqs = append(reqs, models.ActionRequest{
			GroupID:        event.ChatID,
			UserID:         authorID,
			Action:         models.ActionPurge,
			MessageIDs:     ids,
			Reason:         fmt.Sprintf("cmd:purge by admin:%d", event.UserID),
			ActorID:        event.UserID,
			Producer:       producerPurge,
			AuthorID:       authorID,
			DecisionID:     fmt.Sprintf("cmd:%d:%d:purge:%d", event.ChatID, event.MessageID, authorID),
			IdempotencyKey: fmt.Sprintf("purge:%d:%d:%d-%d", event.ChatID, authorID, ids[0], ids[len(ids)-1]),
		})
	}
	return reqs
}

func purgeAuthorsUnavailableText(lang locale.Lang) string {
	if lang == locale.En {
		return "Could not verify the authors of these messages (a helper userbot account must be present in this group), so nothing was deleted — a blind range delete could remove VIP/admin messages."
	}
	return "نویسندهٔ این پیام‌ها قابل بررسی نیست (حساب کمکی یوزربات باید در گروه حاضر باشد)، پس هیچ پیامی حذف نشد؛ حذف بازه‌ای بدون بررسی نویسنده می‌تواند پیام‌های VIP یا مدیرها را هم پاک کند."
}

// Test seams for the two userbot round trips, in the same spirit as
// Handler's immunity/audit/publish seams (which live in handler.go,
// outside this file's scope): production values call the real agent,
// tests substitute fakes. Package tests must restore them.
var purgeResolveAuthors = func(h *Handler, ctx context.Context, event models.CommandEvent, ids []int64) (map[int64]int64, error) {
	return h.resolvePurgeAuthors(ctx, event, ids)
}

var purgeDelegateDelete = func(h *Handler, ctx context.Context, event models.CommandEvent, ids []int64) (deleted, held int, err error) {
	return h.delegatePurgeToUserbot(ctx, event, ids)
}

// resolvePurgeAuthors asks the helper userbot account who wrote each
// message in ids, through the agent's gated message_authors op with
// this command's explicit identity. Any failure is an error: the
// caller refuses the purge rather than deleting authors-blind.
func (h *Handler) resolvePurgeAuthors(ctx context.Context, event models.CommandEvent, ids []int64) (map[int64]int64, error) {
	if h.pg != nil {
		present, err := h.pg.UserbotPresentInGroup(ctx, event.ChatID)
		if err != nil {
			h.log.Warn("purge: userbot presence check failed — attempting author resolution anyway",
				logger.Error(err), logger.Int64("group_id", event.ChatID))
		} else if !present {
			return nil, fmt.Errorf("no userbot present in group %d", event.ChatID)
		}
	}
	slot, err := h.resolveHelperSlot(ctx)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"chat_id": event.ChatID, "message_ids": ids}
	identity := userbotagent.Identity{
		Caller:     producerPurge,
		ActorID:    event.UserID,
		Reason:     fmt.Sprintf("cmd:purge author resolution by admin:%d", event.UserID),
		DecisionID: fmt.Sprintf("cmd:%d:%d:purge", event.ChatID, event.MessageID),
	}
	respPayload, err := userbotagent.CallAs(ctx, h.js, slot, "message_authors", payload, identity, userbotCallTimeout)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Authors map[string]int64 `json:"authors"`
	}
	if err := json.Unmarshal(respPayload, &resp); err != nil {
		return nil, fmt.Errorf("parse message_authors response: %w", err)
	}
	authors := make(map[int64]int64, len(resp.Authors))
	for idStr, authorID := range resp.Authors {
		var id int64
		if _, err := fmt.Sscanf(idStr, "%d", &id); err == nil {
			authors[id] = authorID
		}
	}
	return authors, nil
}

// delegatePurgeToUserbot asks a "helper"-typed userbot account to delete
// ids directly via MTProto, through the agent's final gate with this
// command's explicit identity: the agent re-resolves every author and
// holds back immune/unknown-author messages itself, reporting both
// counts. Which account handles it is resolved dynamically
// (resolveHelperSlot, installhelper.go); any failure reaches the
// caller, which falls back to the capped per-author Bot-API path.
func (h *Handler) delegatePurgeToUserbot(ctx context.Context, event models.CommandEvent, ids []int64) (deleted, held int, err error) {
	slot, err := h.resolveHelperSlot(ctx)
	if err != nil {
		return 0, 0, err
	}
	payload := map[string]any{"chat_id": event.ChatID, "message_ids": ids}
	identity := userbotagent.Identity{
		Caller:     producerPurge,
		ActorID:    event.UserID,
		Reason:     fmt.Sprintf("cmd:purge by admin:%d", event.UserID),
		DecisionID: fmt.Sprintf("cmd:%d:%d:purge", event.ChatID, event.MessageID),
	}
	respPayload, err := userbotagent.CallAs(ctx, h.js, slot, "delete_messages", payload, identity, userbotCallTimeout)
	if err != nil {
		return 0, 0, err
	}
	var resp struct {
		Deleted  int `json:"deleted"`
		HeldBack int `json:"held_back"`
	}
	if err := json.Unmarshal(respPayload, &resp); err != nil {
		return 0, 0, fmt.Errorf("parse delete_messages response: %w", err)
	}
	return resp.Deleted, resp.HeldBack, nil
}

// finishPurge reports and audits a purge AFTER its result is known:
// count is the real deleted count (userbot path) or the exact queued
// id count (Bot-API path, outcome="queued" in audit). spurge is never
// silent anymore: it notifies the group's log channel when set, else
// the acting admin's private chat, and always writes the audit row.
// An audit failure is returned, never swallowed.
func (h *Handler) finishPurge(ctx context.Context, event models.CommandEvent, silent bool, count, heldBack int, start, end int64, auditAction string, noUserbotNote bool, outcome string) error {
	lang := h.langFor(ctx, event.ChatID)
	text := locale.T(lang, "cmd.purge_done", count)
	if heldBack > 0 {
		if lang == locale.En {
			text += fmt.Sprintf("\n%d message(s) by an immune or unverified author were held back.", heldBack)
		} else {
			text += fmt.Sprintf("\n%d پیام از نویسندهٔ مصون یا بررسی‌نشده نگه داشته شد.", heldBack)
		}
	}
	if noUserbotNote {
		text += "\n\n" + locale.T(lang, "cmd.purge_no_userbot_suffix")
	}

	if !silent {
		confirm := models.ActionRequest{
			GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text,
			Producer: producerPurge, ActorID: event.UserID,
		}
		h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)
	} else {
		// spurge: at minimum the log channel / the admin hears about
		// it — a silent bulk delete with no trace is exactly what
		// the court closed.
		notified := false
		if h.settings != nil {
			if snap, err := h.settings.Get(ctx, event.ChatID); err == nil && snap.Settings.LogChannelID != 0 {
				h.forwardToLogChannel(ctx, snap.Settings.LogChannelID, lang, auditAction, event.ChatID, event.UserID,
					fmt.Sprintf("spurge: %s %d messages (%d-%d), held_back=%d", outcome, count, start, end, heldBack))
				notified = true
			}
		}
		if !notified {
			if botID, has := resolveBotIDFromLabel(event.BotLabel); has {
				notice := models.ActionRequest{
					GroupID: event.UserID, Action: models.ActionSendMessage, BotID: botID,
					Reason:   text,
					Producer: producerPurge, ActorID: event.UserID,
				}
				h.publishBestEffort(ctx, notice.ActionSubject(), notice)
				notified = true
			}
		}
		if !notified && h.log != nil {
			h.log.Warn("spurge: no log channel and no DM route — audit row is the only trace",
				logger.Int64("group_id", event.ChatID), logger.Int64("actor_id", event.UserID))
		}
	}

	if err := h.writeAudit(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.TargetID,
		ActorID:  event.UserID,
		Action:   auditAction,
		Reason:   fmt.Sprintf("%s %d messages (%d-%d), held_back=%d", outcome, count, start, end, heldBack),
		Metadata: map[string]any{
			"count": count, "held_back": heldBack, "silent": silent,
			"producer": producerPurge, "outcome": outcome,
		},
	}); err != nil {
		if h.log != nil {
			h.log.Error("purge: audit write failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		}
		return fmt.Errorf("purge audit: %w", err)
	}
	return nil
}
