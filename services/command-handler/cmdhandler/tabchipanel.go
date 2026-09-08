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

// tabchipanel.go is the Tabchi detector's admin review surface — the
// escape hatch a system that bans people is not allowed to ship without.
//
// Found 2026-08-18 in a self-audit: pgstore.SetTabchiStatus and
// ListTabchiSuspects existed with zero call sites, which meant a user the
// detector confirmed could never be exonerated by anyone, in any group,
// ever. The score is deliberately conservative and the enforcement is
// opt-in, but "conservative" is not the same as "infallible", and an
// automated verdict with no human override is exactly the shape of
// mistake this project has repeatedly refused to ship.
//
// It lives on /superpanel rather than a group's own /panel because Tabchi
// status is fleet-wide state: one confirmed verdict bans that user in
// every group that opted in, so clearing it is a bot-owner decision, not
// one group admin's.

const (
	// superPanelTabchiRoute lists current suspects.
	superPanelTabchiRoute = "sap:tabchi"
	// superPanelTabchiClearPrefix + a numeric user id exonerates one
	// suspect: status becomes "cleared", which RecordTabchiEvidence then
	// treats as terminal — later evidence never re-promotes them, so an
	// admin's judgement is not silently undone by more traffic.
	superPanelTabchiClearPrefix = "sap:tabchi:clear:"
	// superPanelTabchiConfirmPrefix + a numeric user id promotes a
	// "watching" suspect the admin has judged for themselves, without
	// waiting for the score to cross on its own.
	superPanelTabchiConfirmPrefix = "sap:tabchi:confirm:"

	// tabchiListLimit keeps one inline message readable; suspects are
	// ordered by score, so the most serious are always the ones shown.
	tabchiListLimit = 10
)

// renderTabchiSuspects lists confirmed and watched suspects with the
// evidence behind each — §32's explainability requirement applied to the
// detector: an admin deciding whether to clear someone must be able to
// see why the system flagged them, not just that it did.
func (h *Handler) renderTabchiSuspects(ctx context.Context, lang locale.Lang) (text, markup string) {
	rows := [][]inlineButton{}
	body := locale.T(lang, "cmd.tabchi_empty")

	if h.pg != nil {
		// Empty status = every status; confirmed sort first because
		// ListTabchiSuspects orders by score descending and a confirmed
		// suspect necessarily outscores a watched one.
		suspects, err := h.pg.ListTabchiSuspects(ctx, "", tabchiListLimit)
		if err != nil {
			h.log.Warn("tabchi panel: list failed", logger.Error(err))
		} else if len(suspects) > 0 {
			lines := make([]string, 0, len(suspects))
			for _, s := range suspects {
				lines = append(lines, locale.TSafeHTML(lang, "cmd.tabchi_entry_line",
					locale.Mention(s.UserID, ""), s.UserID, statusLabel(lang, s.Status), s.Score, s.AdMessages, s.GroupsHit))

				row := []inlineButton{{
					Text:         locale.TPlain(lang, "cmd.tabchi_clear_btn"),
					CallbackData: fmt.Sprintf("%s%d", superPanelTabchiClearPrefix, s.UserID),
				}}
				// Only a watched suspect can be promoted by hand; a
				// confirmed one is already there, and a cleared one must
				// not be re-condemned by a stray button press.
				if s.Status == pgstore.TabchiWatching {
					row = append(row, inlineButton{
						Text:         locale.TPlain(lang, "cmd.tabchi_confirm_btn"),
						CallbackData: fmt.Sprintf("%s%d", superPanelTabchiConfirmPrefix, s.UserID),
					})
				}
				rows = append(rows, row)
			}
			body = strings.Join(lines, "\n")
		}
	}

	rows = append(rows, []inlineButton{{
		Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: superPanelPickRoute,
	}})
	return locale.T(lang, "cmd.tabchi_header", body), marshalKeyboard(rows)
}

func statusLabel(lang locale.Lang, status string) string {
	switch status {
	case pgstore.TabchiConfirmed:
		return locale.TPlain(lang, "cmd.tabchi_status_confirmed")
	case pgstore.TabchiCleared:
		return locale.TPlain(lang, "cmd.tabchi_status_cleared")
	default:
		return locale.TPlain(lang, "cmd.tabchi_status_watching")
	}
}

// handleTabchiStatusCallback applies a clear/confirm press. Returns false
// when event.Data is not one of this file's routes, so the caller can
// keep matching.
//
// Both directions are root-tier only, re-checked here at press time
// rather than trusted from whoever the button was rendered for — same
// discipline as superPanelAdminRemovePrefix.
func (h *Handler) handleTabchiStatusCallback(ctx context.Context, event models.PanelCallbackEvent, lang locale.Lang) (text, markup, toast string, handled bool) {
	var idStr, status string
	switch {
	case strings.HasPrefix(event.Data, superPanelTabchiClearPrefix):
		idStr, status = strings.TrimPrefix(event.Data, superPanelTabchiClearPrefix), pgstore.TabchiCleared
	case strings.HasPrefix(event.Data, superPanelTabchiConfirmPrefix):
		idStr, status = strings.TrimPrefix(event.Data, superPanelTabchiConfirmPrefix), pgstore.TabchiConfirmed
	default:
		return "", "", "", false
	}

	if !h.isRootSuperAdmin(event.UserID) {
		return "", "", locale.TPlain(lang, "cmd.superpanel_root_only"), true
	}
	targetID, err := commands.ParseInt(idStr, 10, 64)
	if err != nil || targetID == 0 {
		return "", "", "", true
	}
	if h.pg == nil {
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}
	if err := h.pg.SetTabchiStatus(ctx, targetID, status, event.UserID); err != nil {
		h.log.Warn("tabchi panel: status update failed", logger.Error(err),
			logger.Int64("user_id", targetID), logger.String("status", status))
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}
	// An admin override must be visible immediately, not after
	// message-analyzer's TabchiShouldBan cache-aside (tabchicache.go) lets
	// its TTL run out — a freshly-cleared user could otherwise still get
	// banned, or a freshly-confirmed one keep posting, for the rest of the
	// window.
	if h.redis != nil {
		if err := h.redis.ClearTabchiStatusCache(ctx, targetID); err != nil {
			h.log.Debug("tabchi: status cache invalidation failed", logger.Error(err), logger.Int64("user_id", targetID))
		}
	}
	h.log.Info("tabchi status set by admin",
		logger.Int64("user_id", targetID), logger.String("status", status),
		logger.Int64("by", event.UserID))

	text, markup = h.renderTabchiSuspects(ctx, lang)
	return text, markup, locale.TPlain(lang, "cmd.panel_updated"), true
}

// superPanelGlobalPatternsRoute shows prog.md §32.8's shared library.
const superPanelGlobalPatternsRoute = "sap:gpatterns"

// globalPatternMinGroups is the display floor. It matches
// learning-worker's own LEARNING_MIN_UNIVERSAL_GROUPS default rather than
// reading it (that value lives in the worker's config, and this surface
// must not grow a dependency on another service's env) — a mismatch only
// ever hides rows, never invents them.
const globalPatternMinGroups = 3

// renderGlobalPatterns lists the cross-group pattern library.
//
// Added 2026-08-18 after a self-audit found ListGlobalPatterns had zero
// call sites: learning-worker was writing the universal tier to a table
// nothing ever read, so the entire §32.8 feature did nothing observable.
// Read-only on purpose — these are a fleet-wide observation, and turning
// one into enforcement is a per-group decision made through that group's
// own پیشنهادها Apply button, never from here.
func (h *Handler) renderGlobalPatterns(ctx context.Context, lang locale.Lang) (text, markup string) {
	body := locale.T(lang, "cmd.gp_empty")
	if h.pg != nil {
		patterns, err := h.pg.ListGlobalPatterns(ctx, pgstore.LearnAdDomain, globalPatternMinGroups, 20)
		if err != nil {
			h.log.Warn("global patterns: list failed", logger.Error(err))
		} else if len(patterns) > 0 {
			lines := make([]string, 0, len(patterns))
			for _, p := range patterns {
				lines = append(lines, locale.TSafeHTML(lang, "cmd.gp_entry_line", p.Pattern, p.GroupCount, p.HitCount))
			}
			body = strings.Join(lines, "\n")
		}
	}
	rows := [][]inlineButton{{{
		Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: superPanelPickRoute,
	}}}
	return locale.T(lang, "cmd.gp_header", body), marshalKeyboard(rows)
}
