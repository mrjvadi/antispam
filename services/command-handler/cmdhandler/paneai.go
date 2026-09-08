package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
)

// paneai.go is /panel's «هوش مصنوعی» top-level entry (2026-08-29 redesign).
//
// Searched this codebase hard for an existing AI/ML-adjacent admin surface
// before building anything new (per the task's own instruction to reuse
// real capability rather than invent it):
//
//   - learning-worker's recommendations (prog.md §32, panelRouteRecommendations
//     — already a real, live, per-group screen: pending rule-dismissal and
//     ad-domain findings an admin approves/rejects). Real, group-scoped,
//     genuinely ML/heuristic-driven. Reused directly below.
//   - the moderation review queue (panelRouteReviewQueue,
//     CountPendingReviewQueue) — flagged-but-not-yet-actioned moderation
//     events an admin approves/dismisses, the same kind of admin-facing
//     review surface as recommendations. Moved here from the home menu
//     and from تنظیمات پیشرفته (2026-08-29 follow-up: "صف بازبینی و
//     پیشنهادهای هوشمند هم باید بره تو هوش مصنوعی") — both live next to
//     each other below.
//   - NSFWEnabled (advToggles' "nsfw" toggle) — real image-classification
//     gate (nsfw-scanner service). Its live status is shown here read-only.
//     The toggle itself is NOT duplicated onto this screen: findToggle's
//     section-based re-render (renderSectionAfterChange) always redraws
//     whichever TABLE a toggle belongs to (advToggles → تنظیمات پیشرفته),
//     so a second "nsfw" button rendered here would flip the setting but
//     then silently navigate the admin to a different screen than the one
//     they were looking at. This screen used to also carry a "تنظیمات
//     پیشرفته" shortcut button for exactly that reason, but the user found
//     it confusing/redundant with تنظیمات پیشرفته's own home-menu entry
//     and asked to drop it (2026-08-29) — an admin who wants to flip NSFW
//     now goes back to Home and opens تنظیمات پیشرفته directly, same as
//     any other toggle not shown here.
//   - BlockTabchi (ownerToggles' "tabchi") — real, but per its own doc
//     comment a bot-owner/fleet decision, not a group admin's; shown here
//     read-only, same as تنظیمات پیشرفته's own tabchi info screen.
//   - message-analyzer's Rule Engine (RulePolicy.AIEnabled/AIMode) — grepped
//     for a real consumer: RulePolicy.AIMode is read nowhere yet (its own
//     doc comment says so explicitly — "Phase G, blocked on
//     OPENROUTER_API_KEY"), so there is nothing live to surface for it.
//     Left out rather than wiring a screen to a setting nothing consults.

// renderAIHome builds هوش مصنوعی's screen: live status for the two real
// per-group AI/ML-adjacent settings, and navigation to صف بازبینی and
// پیشنهادها, the two real screens that actually let an admin act on
// something here.
func (h *Handler) renderAIHome(ctx context.Context, lang locale.Lang, groupID int64, settings groupsettings.Settings) (text, markup string) {
	var recommendations, pendingReview int64
	if h.pg != nil {
		// Both halves of what renderRecommendations actually shows must be
		// counted here, or the badge lies. Found live 2026-09-03: this read
		// only CountRuleRecommendations, so a group whose pending proposals
		// were all learning-worker findings saw «پیشنهادهای هوشمند (۰)» on
		// this screen and three real, actionable rows behind it.
		recommendations, _ = h.countRuleRecommendationsCached(ctx, groupID, recommendationMinSamples, recommendationMinDismissalRate)
		if learned, err := h.pg.CountPendingLearningRecommendations(ctx, groupID); err == nil {
			recommendations += learned
		}
		pendingReview, _ = h.countPendingReviewQueueCached(ctx, groupID)
	}

	lines := []string{
		locale.T(lang, "cmd.panel_ai_header"),
		"",
		advStatusLine(lang, "cmd.panel_toggle_nsfw", onOffLabel(lang, settings.NSFWEnabled)),
		advStatusLine(lang, "cmd.panel_toggle_tabchi", onOffLabel(lang, settings.BlockTabchi)),
		advStatusLine(lang, "cmd.panel_ai_pending_recommendations", fmt.Sprintf("%d", recommendations)),
	}
	text = strings.Join(lines, "\n")

	rows := [][]inlineButton{
		{{Text: fmt.Sprintf(locale.TPlain(lang, "cmd.panel_menu_review_queue"), pendingReview), CallbackData: panelRouteReviewQueue}},
		{{Text: locale.T(lang, "cmd.panel_menu_recommendations", recommendations), CallbackData: panelRouteRecommendations}},
		{{
			Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteHome,
			Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back"),
		}},
	}
	return text, marshalKeyboard(rows)
}
