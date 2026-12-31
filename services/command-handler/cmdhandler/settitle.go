package cmdhandler

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// settitleTitleFromArgs computes the title text out of a settitle command's
// arguments: "/settitle <title>" in reply to someone, or "/settitle
// @username <title>" / "/settitle <user_id> <title>" with the target named
// inline.
//
// Real bug fixed 2026-08-28 (Phase 4 of the commandengine migration, see
// plans/shimmying-rolling-pillow.md): this used to be its own ad hoc "first
// token is the target, join the rest" split (Fields(args)[1:]),
// independently of what resolveTarget itself actually used to find that
// target. resolveTarget has been order-independent since the "سکوت ۳ ساعت
// @user" mute bug (splitCommandArgs, commandargs.go) — the target may
// appear anywhere in Args, not only first. So "/settitle عالی @username"
// (title text before the target) resolved the target correctly but
// silently produced the WRONG title ("@username" instead of "عالی"),
// because the naive split assumed position. Now reuses the exact same
// splitCommandArgs the real resolveTarget is built on — its Duration field
// is "every token not claimed as the target," in original order, which is
// exactly the title text wanted here (the same trick promoteTitleFromArgs,
// modconfirm.go, already uses for promote's own custom-title argument).
func settitleTitleFromArgs(event models.CommandEvent) string {
	title := strings.TrimSpace(event.Args)
	if event.TargetID == 0 {
		// No reply — one token in Args was the target; splitCommandArgs
		// (the same classifier resolveTarget itself uses) finds it
		// wherever it sits and returns everything else, in order.
		title = strings.TrimSpace(splitCommandArgs(title).Duration)
	}
	return title
}

// handleSetTitleCommand sets a target user's custom title/nickname shown in
// /info ("لقب کاربر"). Usage: reply to the user with "/settitle <title>", or
// "/settitle @username <title>" / "/settitle <user_id> <title>" without a
// reply — in the latter two forms one token is the target (consumed by
// resolveTarget) and everything else is the title text (see
// settitleTitleFromArgs' own doc comment for the bug this fixes).
func (h *Handler) handleSetTitleCommand(ctx context.Context, event models.CommandEvent) {
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil {
		h.log.Warn("settitle: cannot resolve target", logger.Error(err), logger.Int64("group_id", event.ChatID))
		return
	}

	title := settitleTitleFromArgs(event)
	lang := h.langFor(ctx, event.ChatID)

	if title == "" {
		// No new title text was given. Rather than always showing the
		// generic usage text, show the target's current title when one
		// was actually resolved — reading a title is not the same
		// privilege as setting one, so this bypasses mayTitleTarget
		// entirely (2026-08-25 user request: «وقتی می‌نویسی لقب روی
		// کاربر باید لقبش رو نمایش بده»).
		if current, found := h.resolveTitle(ctx, lang, event.ChatID, targetID); found {
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.settitle_check_result", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)), current))
		} else {
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.settitle_check_none"))
		}
		return
	}

	if allowed, reasonKey := h.mayTitleTarget(ctx, event.ChatID, event.UserID, targetID); !allowed {
		h.replyAndCleanup(ctx, event, locale.T(lang, reasonKey))
		return
	}

	if err := h.settings.SetUserTitle(ctx, event.ChatID, targetID, event.UserID, title); err != nil {
		h.log.Error("settitle: failed to save", logger.Error(err))
		return
	}

	confirm := models.ActionRequest{
		GroupID: event.ChatID,
		Action:  models.ActionSendMessage,
		Reason:  locale.T(lang, "cmd.settitle_confirm", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)), title),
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

	// Real gap fixed 2026-08-28 (Phase 4): settitle used to write NO audit
	// row at all — a successful title change left no trace in audit_log,
	// unlike every moderation/list-membership command. "settitle" (lowercase,
	// matching this project's existing action-string convention, e.g.
	// allowlists.go's "allow_mention") is not consulted by any of
	// pgstore's `action IN (...)` filters (store.go/learning.go), so
	// introducing it changes no existing query's results.
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, TargetID: targetID,
		Action: "settitle", Reason: title,
		Metadata: map[string]any{"title": title},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}
}

// handleClearTitleCommand is handleSetTitleCommand's exact inverse
// (2026-08-26, "Titleuser { Set / Del / Call }" — Set and Call already
// existed, Del never did, so a title once given could never be taken
// back). Same target resolution as /settitle, same mayTitleTarget gate
// (removing a title is the same authority question as granting one — the
// same tier that may name someone may also un-name them).
func (h *Handler) handleClearTitleCommand(ctx context.Context, event models.CommandEvent) {
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil {
		h.log.Warn("cleartitle: cannot resolve target", logger.Error(err), logger.Int64("group_id", event.ChatID))
		return
	}
	lang := h.langFor(ctx, event.ChatID)

	if allowed, reasonKey := h.mayTitleTarget(ctx, event.ChatID, event.UserID, targetID); !allowed {
		h.replyAndCleanup(ctx, event, locale.T(lang, reasonKey))
		return
	}

	if err := h.settings.ClearUserTitle(ctx, event.ChatID, targetID); err != nil {
		h.log.Error("cleartitle: failed to save", logger.Error(err))
		return
	}

	confirm := models.ActionRequest{
		GroupID: event.ChatID,
		Action:  models.ActionSendMessage,
		Reason:  locale.T(lang, "cmd.cleartitle_confirm", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID))),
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

	// Same real gap as handleSetTitleCommand's own fix above — cleartitle
	// wrote no audit row either.
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, TargetID: targetID,
		Action: "cleartitle",
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}
}
