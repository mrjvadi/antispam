// Package cmdhandler's globalauditpanel.go: two /superpanel screens a root
// admin had no equivalent for before — a fleet-wide view of recent
// moderation actions (Task: "Global audit-log viewer") and a fleet-wide
// view of recent ban actions (Task: "Global ban-list viewer"). Only
// per-group views existed previously (reviewqueue.go's صف بازبینی,
// lists.go's /banlist — the latter is actually the global *blacklist*
// table, a different thing from "everyone ever banned via /ban").
//
// Entry point: both are reached from renderSuperAdminHelp's screen (two
// new rows appended below its existing Back button) rather than a new
// button on the superPanelPick home grid or the group-picker page — the
// task brief explicitly forbids touching renderSuperAdminPicker's
// existing button grid, and renderSuperAdminHelp is already the "system-
// wide reference" screen a root admin lands on for cross-fleet
// information, so appending here needs no restructuring of anything
// another workstream owns.
//
// Both screens reuse the exact pagination shape renderSuperAdminGroupPicker
// established (superPanelGroupsPageRoute's "route:<page>" callback_data,
// prev/next nav row, Back row last) rather than inventing a second
// convention.
package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// superPanelAuditLogRoute/superPanelBanListRoute are the two new screens'
// base routes ("sap:auditlog"/"sap:banlist"; "sap:auditlog:<page>"/
// "sap:banlist:<page>" for pagination), following the exact naming
// convention superPanelGroupsRoute set.
const (
	superPanelAuditLogRoute = "sap:auditlog"
	superPanelBanListRoute  = "sap:banlist"
)

// globalAuditLogPageSize/globalBanListPageSize match superAdminGroupsPageSize
// — the same 12-row-per-page convention every other /superpanel list uses.
const (
	globalAuditLogPageSize = 12
	globalBanListPageSize  = 12
)

func superPanelAuditLogPageRoute(page int) string {
	return fmt.Sprintf("%s:%d", superPanelAuditLogRoute, page)
}

func superPanelBanListPageRoute(page int) string {
	return fmt.Sprintf("%s:%d", superPanelBanListRoute, page)
}

// auditActionLine renders one audit_log row as a single compact line,
// following the cmd.rq_entry_line/cmd.banlist_line convention already
// established for "one line per DB row" screens: timestamp, group id
// (title when cheaply resolvable, else the numeric id — same fallback
// resolveGroupLabel uses elsewhere on this surface), action, actor (a
// real {mention} when actor_id is a human, "System" when it's an
// automated action with no human actor — actor_id is 0/NULL in that
// case, see action-worker's finish()), and the rule name when the
// action was automated.
func (h *Handler) auditActionLine(ctx context.Context, lang locale.Lang, n int, groupID, targetID, actorID int64, action, ruleName string, when string) string {
	groupLabel := h.resolveGroupLabel(ctx, lang, groupID)

	actorText := locale.T(lang, "cmd.superpanel_auditlog_system_actor")
	if actorID != 0 {
		actorText = locale.TSafeHTML(lang, "cmd.superpanel_auditlog_actor", locale.Mention(actorID, h.userLabel(ctx, 0, actorID)))
	}

	targetText := "-"
	if targetID != 0 {
		targetText = locale.TSafeHTML(lang, "cmd.superpanel_auditlog_actor", locale.Mention(targetID, h.userLabel(ctx, 0, targetID)))
	}

	if ruleName != "" {
		return locale.TSafeHTML(lang, "cmd.superpanel_auditlog_line_rule", n, when, groupLabel, action, targetText, actorText, ruleName)
	}
	return locale.TSafeHTML(lang, "cmd.superpanel_auditlog_line", n, when, groupLabel, action, targetText, actorText)
}

// renderGlobalAuditLog is the fleet-wide moderation-action viewer — every
// group's audit_log rows merged into one chronological, paginated list.
func (h *Handler) renderGlobalAuditLog(ctx context.Context, lang locale.Lang, page int) (text, markup string) {
	if page < 0 {
		page = 0
	}

	total := 0
	if h.pg != nil {
		if c, err := h.pg.CountAuditLog(ctx); err == nil {
			total = c
		} else {
			h.log.Warn("superpanel: count audit log failed", logger.Error(err))
		}
	}
	pageCount := (total + globalAuditLogPageSize - 1) / globalAuditLogPageSize
	if pageCount > 0 && page >= pageCount {
		page = pageCount - 1
	}

	var lines []string
	if h.pg != nil {
		entries, err := h.pg.ListRecentAuditLog(ctx, globalAuditLogPageSize, page*globalAuditLogPageSize)
		if err != nil {
			h.log.Warn("superpanel: list audit log failed", logger.Error(err))
		}
		for i, e := range entries {
			n := page*globalAuditLogPageSize + i + 1
			lines = append(lines, h.auditActionLine(ctx, lang, n, e.GroupID, e.TargetID, e.ActorID, e.Action, e.RuleName, formatGroupDateTime(lang, e.CreatedAt)))
		}
	}

	rows := [][]inlineButton{}
	nav := make([]inlineButton, 0, 2)
	if page > 0 {
		nav = append(nav, inlineButton{Text: locale.TPlain(lang, "cmd.panel_previous_page"), CallbackData: superPanelAuditLogPageRoute(page - 1), Style: navButtonStyle("prev_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("prev_page")})
	}
	if page+1 < pageCount {
		nav = append(nav, inlineButton{Text: locale.TPlain(lang, "cmd.panel_next_page"), CallbackData: superPanelAuditLogPageRoute(page + 1), Style: navButtonStyle("next_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("next_page")})
	}
	if len(nav) > 0 {
		rows = append(rows, nav)
	}
	rows = append(rows, []inlineButton{{
		Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: superPanelHelpRoute,
		Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back"),
	}})

	if len(lines) == 0 {
		return locale.T(lang, "cmd.superpanel_auditlog_empty"), marshalKeyboard(rows)
	}
	body := strings.Join(lines, "\n")
	header := locale.T(lang, "cmd.superpanel_auditlog_header", body)
	if pageCount > 1 {
		header = fmt.Sprintf("%s\n\n%s", header, fmt.Sprintf(locale.T(lang, "cmd.panel_page_label"), page+1, pageCount))
	}
	return header, marshalKeyboard(rows)
}

// renderGlobalBanList is the fleet-wide ban-action viewer — v1 ships as a
// chronological log of recent ban/global_ban audit_log rows, NOT
// deduplicated "who is currently banned" (see pgstore.ListRecentGlobalBans'
// own comment for why the net-state version is a follow-up, not this pass).
func (h *Handler) renderGlobalBanList(ctx context.Context, lang locale.Lang, page int) (text, markup string) {
	if page < 0 {
		page = 0
	}

	total := 0
	if h.pg != nil {
		if c, err := h.pg.CountRecentGlobalBans(ctx); err == nil {
			total = c
		} else {
			h.log.Warn("superpanel: count global bans failed", logger.Error(err))
		}
	}
	pageCount := (total + globalBanListPageSize - 1) / globalBanListPageSize
	if pageCount > 0 && page >= pageCount {
		page = pageCount - 1
	}

	var lines []string
	if h.pg != nil {
		entries, err := h.pg.ListRecentGlobalBans(ctx, globalBanListPageSize, page*globalBanListPageSize)
		if err != nil {
			h.log.Warn("superpanel: list global bans failed", logger.Error(err))
		}
		for i, e := range entries {
			n := page*globalBanListPageSize + i + 1
			groupLabel := h.resolveGroupLabel(ctx, lang, e.GroupID)
			actorText := locale.T(lang, "cmd.superpanel_auditlog_system_actor")
			if e.ActorID != 0 {
				actorText = locale.TSafeHTML(lang, "cmd.superpanel_auditlog_actor", locale.Mention(e.ActorID, h.userLabel(ctx, 0, e.ActorID)))
			}
			lines = append(lines, locale.TSafeHTML(lang, "cmd.superpanel_banlist_global_line", n, formatGroupDateTime(lang, e.CreatedAt), groupLabel, locale.Mention(e.UserID, h.userLabel(ctx, 0, e.UserID)), actorText, e.Reason))
		}
	}

	rows := [][]inlineButton{}
	nav := make([]inlineButton, 0, 2)
	if page > 0 {
		nav = append(nav, inlineButton{Text: locale.TPlain(lang, "cmd.panel_previous_page"), CallbackData: superPanelBanListPageRoute(page - 1), Style: navButtonStyle("prev_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("prev_page")})
	}
	if page+1 < pageCount {
		nav = append(nav, inlineButton{Text: locale.TPlain(lang, "cmd.panel_next_page"), CallbackData: superPanelBanListPageRoute(page + 1), Style: navButtonStyle("next_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("next_page")})
	}
	if len(nav) > 0 {
		rows = append(rows, nav)
	}
	rows = append(rows, []inlineButton{{
		Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: superPanelHelpRoute,
		Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back"),
	}})

	if len(lines) == 0 {
		return locale.T(lang, "cmd.superpanel_banlist_global_empty"), marshalKeyboard(rows)
	}
	body := strings.Join(lines, "\n")
	header := locale.T(lang, "cmd.superpanel_banlist_global_header", body)
	if pageCount > 1 {
		header = fmt.Sprintf("%s\n\n%s", header, fmt.Sprintf(locale.T(lang, "cmd.panel_page_label"), page+1, pageCount))
	}
	return header, marshalKeyboard(rows)
}

// handleGlobalAuditPanelCallback routes "sap:auditlog[:<page>]" and
// "sap:banlist[:<page>]" — called from handleSuperPanelCallback's if-chain
// (superpanel.go), same pattern as its other route dispatches. Returns
// handled=false for anything else so the caller's chain continues.
func (h *Handler) handleGlobalAuditPanelCallback(ctx context.Context, data string, lang locale.Lang) (text, markup string, handled bool) {
	if data == superPanelAuditLogRoute || strings.HasPrefix(data, superPanelAuditLogRoute+":") {
		page := 0
		if rest, ok := strings.CutPrefix(data, superPanelAuditLogRoute+":"); ok {
			if p, err := commands.ParseInt(rest, 10, 64); err == nil {
				page = int(p)
			}
		}
		text, markup = h.renderGlobalAuditLog(ctx, lang, page)
		return text, markup, true
	}
	if data == superPanelBanListRoute || strings.HasPrefix(data, superPanelBanListRoute+":") {
		page := 0
		if rest, ok := strings.CutPrefix(data, superPanelBanListRoute+":"); ok {
			if p, err := commands.ParseInt(rest, 10, 64); err == nil {
				page = int(p)
			}
		}
		text, markup = h.renderGlobalBanList(ctx, lang, page)
		return text, markup, true
	}
	return "", "", false
}
