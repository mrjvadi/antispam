package cmdhandler

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// renderReviewQueue builds صف بازبینی (phase 3K, prog.md §45): the oldest
// reviewQueueListLimit pending entries, each with its own تایید/رد row.
// Best-effort: a lookup failure renders as empty rather than blocking
// navigation, same convention as لیست‌ها.
func (h *Handler) renderReviewQueue(ctx context.Context, lang locale.Lang, groupID int64) (text, replyMarkup string) {
	rows := [][]inlineButton{}
	body := locale.T(lang, "cmd.rq_empty")

	if h.pg != nil {
		if entries, err := h.pg.ListPendingReviewQueue(ctx, groupID, reviewQueueListLimit); err == nil && len(entries) > 0 {
			lines := make([]string, 0, len(entries))
			for i, e := range entries {
				n := i + 1
				lines = append(lines, locale.TSafeHTML(lang, "cmd.rq_entry_line", n, e.ViolationType, censorDetail(e.ViolationType, e.Detail), locale.Mention(e.UserID, "")))
				rows = append(rows, []inlineButton{
					{Text: locale.TPlain(lang, "cmd.rq_approve_btn"), CallbackData: fmt.Sprintf("%s%d", panelReviewApprovePrefix, e.ID)},
					{Text: locale.TPlain(lang, "cmd.rq_dismiss_btn"), CallbackData: fmt.Sprintf("%s%d", panelReviewDismissPrefix, e.ID)},
				})
			}
			body = strings.Join(lines, "\n")
		}
	}

	// Reached only from هوش مصنوعی (panelRouteAI) — Back returns there, not
	// to the home menu, matching every other sub-screen's convention of
	// returning to its real immediate parent (bug found by a structural
	// audit: this used to hardcode panelRouteHome).
	rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteAI, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}})
	return locale.T(lang, "cmd.rq_header", body), marshalKeyboard(rows)
}

// resolveReviewQueueEntry applies one تایید/رد press: marks the entry
// resolved and, only when approved, rebuilds the original Violation from
// the stored row and publishes the same action
// models.BuildActionsFromViolations would have produced automatically had
// its Confidence not been below the review threshold. idStr comes
// straight from callback_data, so a malformed id is treated as a no-op
// rather than a panic. targetGroupID/actorID come from renderPanelRoute's
// caller — targetGroupID is the group whose queue this is, actorID is who
// pressed the button (both the same as the panel's own chat when this
// runs in-group; different when it runs from a private-chat panel
// session, see panelpv.go).
func (h *Handler) resolveReviewQueueEntry(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, idStr string, approve bool) (text, replyMarkup string) {
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return h.renderReviewQueue(ctx, lang, targetGroupID)
	}
	_, _ = h.applyReviewDecision(ctx, id, actorID, approve)
	return h.renderReviewQueue(ctx, lang, targetGroupID)
}

// applyReviewDecision is resolveReviewQueueEntry's core (approve/dismiss +,
// only on approve, rebuild and publish the original action) factored out
// so /resolveviolation and /ignoreviolation (plan 008 §8.3) can reuse the
// exact same logic without also inheriting the panel-specific "re-render
// the whole queue with buttons" return shape. Returns the resolved entry's
// group/user (for a command reply's own audit line) and whether it found
// a matching pending entry at all.
func (h *Handler) applyReviewDecision(ctx context.Context, id, actorID int64, approve bool) (found bool, err error) {
	if h.pg == nil {
		return false, fmt.Errorf("no postgres store configured")
	}
	status := "dismissed"
	if approve {
		status = "approved"
	}
	entry, err := h.pg.ResolveReviewQueueEntry(ctx, id, actorID, status)
	if err != nil {
		return false, err
	}
	if approve {
		v := models.Violation{
			Type:        models.ViolationType(entry.ViolationType),
			Detail:      entry.Detail,
			Severity:    entry.Severity,
			Rule:        entry.RuleName,
			RuleVersion: entry.RuleVersion,
			Confidence:  entry.Confidence,
		}
		te := models.TextEvent{ChatID: entry.GroupID, UserID: entry.UserID, MessageID: entry.MessageID}
		// policies stays nil: pgstore.ReviewQueueEntry has no policy_key
		// column, so a PolicyKey the original rule set (plan 034) can't be
		// reconstructed here even if it had one — wiring this needs a
		// schema migration, out of scope for plan 034's "wire an
		// already-computed value through an already-existing parameter."
		for _, action := range models.BuildActionsFromViolations(h.langFor(ctx, entry.GroupID), te, []models.Violation{v}, nil) {
			h.publishBestEffort(ctx, action.ActionSubject(), action)
		}
	}
	return true, nil
}
