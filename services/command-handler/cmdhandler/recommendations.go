package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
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
		if stats, err := h.getRuleFalsePositiveStatsCached(ctx, groupID, recommendationMinSamples, recommendationMinDismissalRate); err == nil && len(stats) > 0 {
			lines := make([]string, 0, len(stats))
			for _, s := range stats {
				lines = append(lines, locale.TSafeHTML(lang, "cmd.rec_entry_line", s.RuleName, s.Dismissed, s.Total, s.DismissalRate*100))
				if _, ok := ruleNameToToggleKey[s.RuleName]; ok {
					rows = append(rows, []inlineButton{
						{Text: locale.TPlain(lang, "cmd.rec_apply_btn"), CallbackData: fmt.Sprintf("%s%s", panelRecApplyPrefix, s.RuleName)},
					})
				}
			}
			body = strings.Join(lines, "\n")
		}
	}

	// learning-worker's own findings (prog.md §32.3/§32.4/§32.5), appended
	// to the review-queue-derived ones above.
	//
	// Each carries a Dismiss button — added 2026-08-18 after a self-audit
	// found ResolveLearningRecommendation had zero call sites, which meant
	// a proposal an admin disagreed with had no way to go away and would
	// be re-rendered forever. §32.6 lists "Reject"/"Ignore" as required
	// admin options, and a dismissal is itself a learning signal.
	//
	// An ad_domain finding additionally gets an Apply button, because it
	// is the one kind with a single unambiguous remedy: add that domain to
	// the group's filters. The other two (a rule reversing too often, a
	// group-wide coverage gap) have no one correct fix the bot could pick
	// on the admin's behalf, so they stay evidence to read.
	if h.pg != nil {
		if recs, err := h.pg.ListLearningRecommendations(ctx, groupID, learningRecommendationLimit); err == nil && len(recs) > 0 {
			lines := make([]string, 0, len(recs))
			for _, r := range recs {
				subject := r.Subject
				if subject == "" {
					subject = locale.TPlain(lang, "cmd.learn_subject_group")
				}
				lines = append(lines, locale.TSafeHTML(lang, "cmd.learn_"+r.Kind, subject, r.Hits, r.SampleSize, r.Confidence*100, r.WindowDays))

				row := []inlineButton{}
				if r.Kind == pgstore.LearnAdDomain && r.Subject != "" {
					row = append(row, inlineButton{
						Text:         locale.TPlain(lang, "cmd.learn_apply_domain_btn", r.Subject),
						CallbackData: fmt.Sprintf("%s%d", panelLearnApplyPrefix, r.ID),
					})
				}
				row = append(row, inlineButton{
					Text:         locale.TPlain(lang, "cmd.learn_dismiss_btn"),
					CallbackData: fmt.Sprintf("%s%d", panelLearnDismissPrefix, r.ID),
				})
				rows = append(rows, row)
			}
			learned := strings.Join(lines, "\n")
			if body == locale.T(lang, "cmd.rec_empty") {
				body = learned
			} else {
				body += "\n" + learned
			}
		}
	}

	// Reached only from هوش مصنوعی (panelRouteAI) — Back returns there, not
	// to the home menu, matching every other sub-screen's convention of
	// returning to its real immediate parent (bug found by a structural
	// audit: this used to hardcode panelRouteHome).
	rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteAI, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}})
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
				if err := h.auditRequired(ctx, pgstore.AuditEntry{
					GroupID: groupID,
					Action:  "settings_change:" + toggle.Key,
					Reason:  fmt.Sprintf("recommendation applied: %s -> false", toggle.Key),
					Metadata: map[string]any{
						"field": toggle.Key, "value": false, "version": after.Version, "source": "recommendation",
					},
				}); err != nil {
					text, markup := h.renderRecommendations(ctx, lang, groupID)
					return auditFailureText(lang) + "\n\n" + text, markup
				}
			}
		}
	}
	return h.renderRecommendations(ctx, lang, groupID)
}

// resolveLearningRecommendation records an admin's Approve/Reject on one
// learning-worker finding (prog.md §32.6), and on approve performs the
// single remedy that finding implies.
//
// Only ad_domain findings are applicable, and their remedy is to add the
// domain to this group's filters — the existing per-group blocked-text
// mechanism, so the learning loop terminates in machinery that already
// works rather than a new enforcement path. Everything else can only be
// dismissed; approving a "this rule reverses too often" observation would
// require the bot to guess which of several possible loosenings the admin
// meant, and §32.5 forbids exactly that kind of inference.
//
// Both directions are an explicit admin button press — §32.5's approval
// gate. Nothing here ever runs on its own.
func (h *Handler) resolveLearningRecommendation(ctx context.Context, lang locale.Lang, groupID, adminID int64, idStr string, approve bool) (text, markup, toast string) {
	render := func() (string, string) { return h.renderRecommendations(ctx, lang, groupID) }

	id, err := commands.ParseInt(idStr, 10, 64)
	if err != nil || h.pg == nil {
		t, m := render()
		return t, m, ""
	}

	status := pgstore.LearnDismissed
	if approve {
		status = pgstore.LearnApplied
	}
	rec, err := h.pg.ResolveLearningRecommendation(ctx, id, adminID, status)
	if err != nil {
		// Already resolved by someone else, or gone — re-render rather
		// than reporting an error the admin can do nothing about.
		t, m := render()
		return t, m, ""
	}

	// Guard against a stale button naming another group's finding: the
	// callback carries only an id, so the group is re-checked against the
	// row itself rather than trusted from the panel it was rendered in.
	if rec.GroupID != groupID {
		t, m := render()
		return t, m, locale.TPlain(lang, "cmd.panel_error")
	}

	if approve && rec.Kind == pgstore.LearnAdDomain && rec.Subject != "" {
		if _, _, err := h.settings.SaveFilter(ctx, groupID, rec.Subject, adminID); err != nil {
			h.log.Warn("learning: applying domain filter failed", logger.Error(err),
				logger.Int64("group_id", groupID), logger.String("domain", rec.Subject))
			t, m := render()
			return t, m, locale.TPlain(lang, "cmd.panel_error")
		}
		h.log.Info("learning recommendation applied",
			logger.Int64("group_id", groupID), logger.String("domain", rec.Subject),
			logger.Int64("by", adminID))
	}

	t, m := render()
	return t, m, locale.TPlain(lang, "cmd.panel_updated")
}
