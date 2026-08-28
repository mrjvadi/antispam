package cmdhandler

import (
	"context"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// profanityreveal.go answers the "see what they actually said" button
// message-analyzer now attaches to a profanity-notice (see that module's
// own profanityreveal.go): a Telegram answerCallbackQuery toast, visible
// only to whoever pressed it, never an edit — editing the group-visible
// notice itself would print the flagged text back into the same group the
// lock just removed it from, exactly the leak command-handler/censor.go
// already exists to prevent for the review queue's own display.

// revealCallbackPrefix identifies this button's callback_data
// ("rvl:<message_id>"). Must match message-analyzer's own copy
// (services/message-analyzer/msganalyzer/profanityreveal.go) and
// dispatcher's own copy (services/dispatcher/dispatcher/callback.go) —
// three independent Go modules, so a plain duplicated string constant,
// not an import, same convention this codebase already uses for
// helpCallbackPrefix/panelCallbackPrefix. Deliberately NOT nested under
// panelCallbackPrefix ("pnl:..."-style): this button lives on a
// standalone moderation notice, not inside an open /panel session, so it
// carries no panel message-state to look up.
const revealCallbackPrefix = "rvl:"

// revealToastMaxRunes bounds the embedded flagged text so the whole toast
// stays comfortably under Telegram's answerCallbackQuery text cap (0-200
// characters, per the Bot API's own documented limit) even after the
// locale template's own prefix wording is added.
const revealToastMaxRunes = 160

// truncateForToast shortens s to at most n runes, marking a cut with "…"
// so an admin can tell the toast is partial rather than the whole message.
func truncateForToast(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

// revealToastText is handleRevealCallback's pure decision core: given
// whether the presser is an admin and whether archived text was found for
// the message, what the toast should say. Kept separate from the
// permission/Mongo I/O around it so it's unit-testable without a live
// Mongo/Postgres — same split this codebase already uses for
// currentLockMode/lockModeRow (see panellockmode_test.go).
func revealToastText(lang locale.Lang, allowed bool, text string, found bool) string {
	if !allowed {
		return locale.TPlain(lang, "cmd.panel_no_permission")
	}
	if !found {
		return locale.TPlain(lang, "cmd.reveal_not_found")
	}
	return locale.TPlain(lang, "cmd.reveal_toast", truncateForToast(text, revealToastMaxRunes))
}

// handleRevealCallback answers a "rvl:<message_id>" button press. Re-checks
// CanBan on every press — anyone in the group can physically press an
// inline button, not just an admin — matching handleHelpCallback's own
// "re-check every click" reasoning; a stale notice could still be sitting
// in the group after the presser lost admin rights, or a non-admin member
// could press it directly.
func (h *Handler) handleRevealCallback(ctx context.Context, event models.PanelCallbackEvent) {
	lang := h.langFor(ctx, event.ChatID)

	allowed, err := h.settings.CanBan(ctx, event.ChatID, event.UserID)
	if err != nil {
		allowed = false
	}

	var text string
	var found bool
	if allowed && h.mongo != nil {
		if msgID, perr := strconv.ParseInt(strings.TrimPrefix(event.Data, revealCallbackPrefix), 10, 64); perr == nil {
			if t, ok, gerr := h.mongo.GetArchivedMessageText(ctx, event.ChatID, msgID); gerr == nil && ok && strings.TrimSpace(t) != "" {
				text, found = t, true
			}
		}
	}

	h.answerPanelCallback(ctx, event, revealToastText(lang, allowed, text, found))
}
