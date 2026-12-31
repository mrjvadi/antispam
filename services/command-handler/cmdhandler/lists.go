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

// listCommandLimit caps every list command below — a bounded, paginated-
// enough display (plan 008 §8.3: "لیست‌ها pagination و permission درست
// داشته باشند") without building real pagination for a first pass.
const listCommandLimit = 20

func (h *Handler) langFor(ctx context.Context, groupID int64) locale.Lang {
	if h.settings != nil {
		if snap, err := h.settings.Get(ctx, groupID); err == nil {
			return locale.Lang(snap.Settings.Language)
		}
	}
	return locale.DefaultLang
}

// targetOrSelf mirrors handleInfoCommand's own "no argument = asking about
// myself" default, reused here for /warns and /violations.
func (h *Handler) targetOrSelf(ctx context.Context, event models.CommandEvent) int64 {
	if event.TargetID != 0 || strings.TrimSpace(event.Args) != "" {
		if resolved, err := h.resolveTarget(ctx, event); err == nil {
			return resolved
		}
	}
	return event.UserID
}

// handleWarnsCommand replies with a user's warns in this group (self by
// default) — read-only, unlike /warn.
func (h *Handler) handleWarnsCommand(ctx context.Context, event models.CommandEvent) {
	targetID := h.targetOrSelf(ctx, event)
	lang := h.langFor(ctx, event.ChatID)

	entries, err := h.pg.ListWarns(ctx, event.ChatID, targetID, listCommandLimit)
	if err != nil {
		h.log.Warn("warns: lookup failed", logger.Error(err))
	}

	body := locale.T(lang, "cmd.warns_empty")
	if len(entries) > 0 {
		lines := make([]string, 0, len(entries))
		for i, e := range entries {
			// The reason is censored for display only — the stored row keeps the
			// real word (see censor.go) — and the timestamp now carries the
			// hour, since "which of today's messages was this" is unanswerable
			// from a date alone.
			lines = append(lines, locale.TSafeHTML(lang, "cmd.warns_line", i+1, censorReason(e.Reason), formatGroupDateTime(lang, e.CreatedAt)))
		}
		body = strings.Join(lines, "\n")
	}

	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.warns_header", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)), body))
}

// handleClearWarnsCommand removes every warn for the target user in this
// group — /clearwarns's full reset, distinct from /unwarn's "undo just the
// last one."
func (h *Handler) handleClearWarnsCommand(ctx context.Context, event models.CommandEvent) error {
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil {
		h.log.Warn("clearwarns: cannot resolve target", logger.Error(err))
		return nil
	}
	lang := h.langFor(ctx, event.ChatID)

	count, err := h.pg.ClearWarns(ctx, event.ChatID, targetID)
	if err != nil {
		return fmt.Errorf("ClearWarns: %w", err)
	}

	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.clearwarns_done", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)), count))

	if count > 0 {
		if err := h.auditRequired(ctx, pgstore.AuditEntry{
			GroupID: event.ChatID, TargetID: targetID, ActorID: event.UserID,
			Action: "clearwarns", Reason: fmt.Sprintf("cleared %d warns", count),
		}); err != nil {
			h.replyAndCleanup(ctx, event, auditFailureText(lang))
			return nil
		}
	}
	return nil
}

// handleBanlistCommand replies with the currently-active global blacklist
// (bounded — /banlist is deliberately global, the blacklist has no
// group_id of its own).
func (h *Handler) handleBanlistCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)

	entries, err := h.pg.ListBlacklist(ctx, listCommandLimit)
	if err != nil {
		h.log.Warn("banlist: lookup failed", logger.Error(err))
	}

	body := locale.T(lang, "cmd.banlist_empty")
	if len(entries) > 0 {
		lines := make([]string, 0, len(entries))
		for i, e := range entries {
			lines = append(lines, locale.TSafeHTML(lang, "cmd.banlist_line", i+1, locale.Mention(e.UserID, ""), e.Reason))
		}
		body = strings.Join(lines, "\n")
	}

	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.banlist_header", body))
}

// handleMutelistCommand replies with this group's currently-muted users —
// see pgstore's active_mutes (Telegram itself has no "list restricted
// members" call, so this is only as accurate as action-worker's own
// mute/unmute tracking).
func (h *Handler) handleMutelistCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)

	entries, err := h.pg.ListActiveMutes(ctx, event.ChatID, listCommandLimit)
	if err != nil {
		h.log.Warn("mutelist: lookup failed", logger.Error(err))
	}

	body := locale.T(lang, "cmd.mutelist_empty")
	if len(entries) > 0 {
		ids := make([]int64, len(entries))
		for i, e := range entries {
			ids[i] = e.UserID
		}
		// One concurrent pass for the whole page instead of a live,
		// possibly-uncached getChatMember per line in sequence — see
		// parallel.go for why a listCommandLimit-long sequential loop of
		// those is a CMD_ACK_WAIT hazard. Line order is unchanged.
		labels := h.userLabels(ctx, event.ChatID, ids)
		lines := make([]string, 0, len(entries))
		for i, e := range entries {
			lines = append(lines, locale.T(lang, "cmd.mutelist_line", i+1, locale.Mention(e.UserID, labels[i])))
		}
		body = strings.Join(lines, "\n")
	}

	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.mutelist_header", body))
}

// handleAdminsCommand replies with the group's current human admins — the
// exact same live getChatAdministrators lookup /panel's لیست‌ها admin
// sub-list already uses, as a plain text reply instead of a panel page.
func (h *Handler) handleAdminsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)

	admins, err := h.getChatAdministrators(ctx, event.ChatID)
	if err != nil {
		h.log.Warn("admins: lookup failed", logger.Error(err))
	}

	var lines []string
	for _, a := range admins {
		if a.IsBot {
			continue
		}
		name := strings.TrimSpace(a.Name)
		if name == "" {
			continue
		}
		lines = append(lines, locale.TSafeHTML(lang, "cmd.panel_admin_line", locale.Mention(a.UserID, name), adminStatusLabel(lang, a.Status)))
	}

	body := locale.T(lang, "cmd.admins_empty")
	if len(lines) > 0 {
		body = strings.Join(lines, "\n")
	}

	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.admins_header", body))
}

// handleViolationsCommand replies with a user's review-queue history in
// this group (self by default), any status — approved/dismissed/pending.
func (h *Handler) handleViolationsCommand(ctx context.Context, event models.CommandEvent) {
	targetID := h.targetOrSelf(ctx, event)
	lang := h.langFor(ctx, event.ChatID)

	entries, err := h.pg.ListReviewQueueForUser(ctx, event.ChatID, targetID, listCommandLimit)
	if err != nil {
		h.log.Warn("violations: lookup failed", logger.Error(err))
	}

	body := locale.T(lang, "cmd.violations_empty")
	if len(entries) > 0 {
		lines := make([]string, 0, len(entries))
		for _, e := range entries {
			lines = append(lines, locale.TSafeHTML(lang, "cmd.violations_line", e.ID, e.ViolationType, e.Status))
		}
		body = strings.Join(lines, "\n")
	}

	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.violations_header", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)), body))
}

// handleResolveViolationCommand / handleIgnoreViolationCommand are thin
// text-command wrappers around applyReviewDecision — the exact same
// approve/dismiss logic /panel's صف بازبینی buttons use (see
// reviewqueue.go), so a review_queue entry can be resolved from either
// surface without duplicating the rebuild-and-publish-action logic.
func (h *Handler) handleResolveViolationCommand(ctx context.Context, event models.CommandEvent) {
	h.resolveViolationByCommand(ctx, event, true, "cmd.resolveviolation_done", "cmd.resolveviolation_notfound")
}

func (h *Handler) handleIgnoreViolationCommand(ctx context.Context, event models.CommandEvent) {
	h.resolveViolationByCommand(ctx, event, false, "cmd.ignoreviolation_done", "cmd.ignoreviolation_notfound")
}

func (h *Handler) resolveViolationByCommand(ctx context.Context, event models.CommandEvent, approve bool, doneKey, notFoundKey string) {
	lang := h.langFor(ctx, event.ChatID)
	id, err := commands.ParseInt(strings.TrimSpace(event.Args), 10, 64)
	if err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, notFoundKey, event.Args))
		return
	}

	// Resolved only as id + this command's group: naming another
	// group's row is refused and leaves it untouched.
	found, err := h.applyReviewDecision(ctx, event.ChatID, id, event.UserID, approve)
	if err != nil {
		if err == errReviewImmune {
			h.replyAndCleanup(ctx, event, immunityRefusalText(lang, "", false))
			return
		}
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	if !found {
		h.replyAndCleanup(ctx, event, locale.T(lang, notFoundKey, id))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, doneKey, id))
}

// replyAndCleanup is the same "send_message then delete the invoking
// command" pattern every read-only list/lookup handler in this package
// uses (Info/Id/Rules/...), factored out for the six list commands above.
func (h *Handler) replyAndCleanup(ctx context.Context, event models.CommandEvent, text string) {
	reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)
	h.cleanupCommandMessage(ctx, event)
}
