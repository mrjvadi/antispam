package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// ruleNameToToggleKey maps a Rule Engine's Name() (stored in
// review_queue.rule_name) to the matching /panel toggle key findToggle
// already knows how to flip off. Only the 6 heuristic content rules from
// phase 3F ever score Confidence, so these are the only rule names that
// can ever appear here — see rules/checks_lang.go.
var ruleNameToToggleKey = map[string]string{
	"cyrillic_text": "cyrillic",
	"english_text":  "english",
	"persian_text":  "persian",
	"zalgo_text":    "zalgo",
	"excess_emoji":  "emoji",
	"mention_spam":  "mention",
}

// renderRecommendations builds پیشنهادها (phase 4, prog.md §32): every
// rule whose real-world dismissal rate in this group crossed the
// recommendation thresholds, each with its own apply button. Best-effort:
// a lookup failure renders as empty rather than blocking navigation.
func (h *Handler) renderRecommendations(ctx context.Context, lang locale.Lang, groupID int64) (text, replyMarkup string) {
	rows := [][]inlineButton{}
	body := locale.T(lang, "cmd.rec_empty")

	if h.pg != nil {
		if stats, err := h.pg.GetRuleFalsePositiveStats(ctx, groupID, recommendationMinSamples, recommendationMinDismissalRate); err == nil && len(stats) > 0 {
			lines := make([]string, 0, len(stats))
			for _, s := range stats {
				lines = append(lines, fmt.Sprintf(locale.T(lang, "cmd.rec_entry_line"), s.RuleName, s.Dismissed, s.Total, s.DismissalRate*100))
				if _, ok := ruleNameToToggleKey[s.RuleName]; ok {
					rows = append(rows, []inlineButton{
						{Text: locale.TPlain(lang, "cmd.rec_apply_btn"), CallbackData: fmt.Sprintf("%s%s", panelRecApplyPrefix, s.RuleName)},
					})
				}
			}
			body = strings.Join(lines, "\n")
		}
	}

	rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteHome}})
	return locale.T(lang, "cmd.rec_header", body), marshalKeyboard(rows)
}

// applyRecommendation turns off the lock behind one recommended rule —
// never automatic, only ever in direct response to an admin's own button
// press (prog.md's "must not silently change rules"). An unrecognized
// rule name (stale button, or a rule that predates ruleNameToToggleKey)
// is a no-op rather than an error.
func (h *Handler) applyRecommendation(ctx context.Context, lang locale.Lang, groupID int64, ruleName string) (text, replyMarkup string) {
	if key, ok := ruleNameToToggleKey[ruleName]; ok {
		if toggle, _, _ := findToggle(key); toggle != nil {
			after, err := h.settings.UpdateSettings(ctx, groupID, func(s *groupsettings.Settings) {
				toggle.Set(s, false)
			})
			if err != nil {
				h.log.Error("recommendation: apply failed", logger.Error(err))
			} else {
				_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
					GroupID: groupID,
					Action:  "settings_change:" + toggle.Key,
					Reason:  fmt.Sprintf("recommendation applied: %s -> false", toggle.Key),
					Metadata: map[string]any{
						"field": toggle.Key, "value": false, "version": after.Version, "source": "recommendation",
					},
				})
			}
		}
	}
	return h.renderRecommendations(ctx, lang, groupID)
}
