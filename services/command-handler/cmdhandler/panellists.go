package cmdhandler

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// panellists.go is /panel's «لیست‌ها» section: twelve read-only views of who
// and what a group currently has on record (2026-08-22 user request).
//
// Read-only on purpose. Every one of these has a command that edits it —
// «معاف», «فیلتر», «سکوت» and so on. A list that also mutates would need a
// confirmation step per row and would double the number of ways each
// setting can change; showing state and changing state are kept apart.
//
// Each view is capped at listedUsersLimit rows. These are diagnostic
// screens, not exports: a group with four thousand blacklist entries needs
// a different tool, and an inline keyboard cannot render one anyway.

const (
	panelRouteListOwners   = "pnl:lists:owners"
	panelRouteListAdmins   = "pnl:lists:admins"
	panelRouteListVIPs     = "pnl:lists:vips"
	panelRouteListFilters  = "pnl:lists:filters"
	panelRouteListMuted    = "pnl:lists:muted"
	panelRouteListBanned   = "pnl:lists:banned"
	panelRouteListWarned   = "pnl:lists:warned"
	panelRouteListExempt   = "pnl:lists:exempt"
	panelRouteListNotes    = "pnl:lists:notes"
	panelRouteListFwdOK    = "pnl:lists:fwdok"
	panelRouteListUserOK   = "pnl:lists:userok"
	panelRouteListSchedule = "pnl:lists:posts"
)

// listEntry is one row of the لیست‌ها menu, and everything needed to draw
// the page behind it. Keeping the menu and the renderers in one table means
// a new list is one entry, and a route can never exist with no page (or a
// page with no way to reach it).
type listEntry struct {
	Route    string
	LabelKey string
	TitleKey string
	Lines    func(h *Handler, ctx context.Context, lang locale.Lang, groupID int64) []string
}

// listMenu is the menu in the order the user specified. Two per row keeps
// twelve entries to six rows, which fits a phone without scrolling.
var listMenu = []listEntry{
	{panelRouteListOwners, "cmd.panel_list_owners", "cmd.panel_list_owners_title",
		func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.chatMemberLines(ctx, lang, g, "creator")
		}},
	{panelRouteListAdmins, "cmd.panel_list_admins", "cmd.panel_list_admins_title",
		func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.chatMemberLines(ctx, lang, g, "administrator")
		}},
	{panelRouteListVIPs, "cmd.panel_list_vips", "cmd.panel_list_vips_title",
		func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.vipLines(ctx, lang, g)
		}},
	{panelRouteListFilters, "cmd.panel_list_filters", "cmd.panel_list_filters_title",
		func(h *Handler, ctx context.Context, _ locale.Lang, g int64) []string {
			return h.filterLines(ctx, g)
		}},
	{panelRouteListMuted, "cmd.panel_list_muted", "cmd.panel_list_muted_title",
		func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.mutedLines(ctx, lang, g)
		}},
	{panelRouteListBanned, "cmd.panel_list_banned", "cmd.panel_list_banned_title",
		func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.bannedLines(ctx, lang, g)
		}},
	{panelRouteListWarned, "cmd.panel_list_warned", "cmd.panel_list_warned_title",
		func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.warnedLines(ctx, lang, g)
		}},
	{panelRouteListExempt, "cmd.panel_list_exempt", "cmd.panel_list_exempt_title",
		func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.exemptLines(ctx, lang, g)
		}},
	{panelRouteListNotes, "cmd.panel_list_notes", "cmd.panel_list_notes_title",
		func(h *Handler, ctx context.Context, _ locale.Lang, g int64) []string {
			return h.noteLines(ctx, g)
		}},
	{panelRouteListFwdOK, "cmd.panel_list_fwd_allowed", "cmd.panel_list_fwd_allowed_title",
		func(h *Handler, ctx context.Context, _ locale.Lang, g int64) []string {
			return h.settingListLines(ctx, g, "forward")
		}},
	{panelRouteListUserOK, "cmd.panel_list_user_allowed", "cmd.panel_list_user_allowed_title",
		func(h *Handler, ctx context.Context, _ locale.Lang, g int64) []string {
			return h.settingListLines(ctx, g, "username")
		}},
	{panelRouteListSchedule, "cmd.panel_list_scheduled", "cmd.panel_list_scheduled_title",
		func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.scheduledPostLines(ctx, lang, g)
		}},
}

// renderListsMenu draws the twelve entries.
func renderListsMenu(lang locale.Lang) (text, replyMarkup string) {
	rows := make([][]inlineButton, 0, len(listMenu)/2+1)
	for i := 0; i < len(listMenu); i += 2 {
		row := make([]inlineButton, 0, 2)
		for j := i; j < i+2 && j < len(listMenu); j++ {
			row = append(row, inlineButton{
				Text:         locale.TPlain(lang, listMenu[j].LabelKey),
				CallbackData: listMenu[j].Route,
			})
		}
		rows = append(rows, row)
	}
	rows = append(rows, []inlineButton{{
		Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteHome,
		Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back"),
	}})
	return locale.T(lang, "cmd.panel_lists_title"), marshalKeyboard(rows)
}

// listPage wraps a rendered body in the section's own frame, with Back
// returning to the لیست‌ها menu rather than the home page.
func listPage(lang locale.Lang, titleKey string, lines []string) (text, replyMarkup string) {
	body := locale.T(lang, "cmd.panel_list_empty")
	if len(lines) > 0 {
		body = strings.Join(lines, "\n")
	}
	rows := [][]inlineButton{{{
		Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteLists,
		Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back"),
	}}}
	return locale.T(lang, titleKey, body), marshalKeyboard(rows)
}

// renderListRoute serves one list. handled is false for anything that is not
// a list route, so the caller can keep matching.
func (h *Handler) renderListRoute(ctx context.Context, lang locale.Lang, groupID int64, data string) (text, markup string, handled bool) {
	for _, e := range listMenu {
		if e.Route != data {
			continue
		}
		text, markup = listPage(lang, e.TitleKey, e.Lines(h, ctx, lang, groupID))
		return text, markup, true
	}
	return "", "", false
}

// ── row builders ─────────────────────────────────────────────────────────
//
// Every one of these swallows its error and returns what it has. A list
// that cannot load should show as empty, not break the admin out of the
// panel — and the reason is always logged, so an empty list that should not
// be empty is diagnosable.

func (h *Handler) chatMemberLines(ctx context.Context, lang locale.Lang, groupID int64, status string) []string {
	admins, err := h.getChatAdministrators(ctx, groupID)
	if err != nil {
		h.log.Warn("lists: getChatAdministrators failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	var out []string
	for _, a := range admins {
		if a.Status != status || a.IsBot {
			continue
		}
		out = append(out, locale.TSafeHTML(lang, "cmd.panel_list_user_line",
			locale.Mention(a.UserID, a.Name), a.UserID))
		if len(out) >= listedUsersLimit {
			break
		}
	}
	return out
}

func (h *Handler) vipLines(ctx context.Context, lang locale.Lang, groupID int64) []string {
	vips, err := h.settings.ListVIPs(ctx, groupID)
	if err != nil {
		h.log.Warn("lists: ListVIPs failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	out := make([]string, 0, len(vips))
	for _, v := range vips {
		out = append(out, locale.TSafeHTML(lang, "cmd.panel_list_user_line",
			locale.Mention(v.UserID, h.userLabel(ctx, groupID, v.UserID)), v.UserID))
		if len(out) >= listedUsersLimit {
			break
		}
	}
	return out
}

func (h *Handler) filterLines(ctx context.Context, groupID int64) []string {
	filters, err := h.settings.ListFilters(ctx, groupID)
	if err != nil {
		h.log.Warn("lists: ListFilters failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	out := make([]string, 0, len(filters))
	for _, f := range filters {
		out = append(out, "• <code>"+escapeListText(f.Trigger)+"</code>")
		if len(out) >= listedUsersLimit {
			break
		}
	}
	return out
}

func (h *Handler) mutedLines(ctx context.Context, lang locale.Lang, groupID int64) []string {
	if h.pg == nil {
		return nil
	}
	mutes, err := h.pg.ListActiveMutes(ctx, groupID, listedUsersLimit)
	if err != nil {
		h.log.Warn("lists: ListActiveMutes failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	out := make([]string, 0, len(mutes))
	for _, m := range mutes {
		out = append(out, locale.TSafeHTML(lang, "cmd.panel_list_user_line",
			locale.Mention(m.UserID, h.userLabel(ctx, groupID, m.UserID)), m.UserID))
	}
	return out
}

func (h *Handler) bannedLines(ctx context.Context, lang locale.Lang, groupID int64) []string {
	if h.pg == nil {
		return nil
	}
	entries, err := h.pg.ListBlacklist(ctx, listedUsersLimit)
	if err != nil {
		h.log.Warn("lists: ListBlacklist failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, locale.TSafeHTML(lang, "cmd.panel_list_user_line",
			locale.Mention(e.UserID, h.userLabel(ctx, groupID, e.UserID)), e.UserID))
	}
	return out
}

func (h *Handler) warnedLines(ctx context.Context, lang locale.Lang, groupID int64) []string {
	if h.pg == nil {
		return nil
	}
	warned, err := h.pg.ListWarnedUsers(ctx, groupID, listedUsersLimit)
	if err != nil {
		h.log.Warn("lists: ListWarnedUsers failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	out := make([]string, 0, len(warned))
	for _, w := range warned {
		out = append(out, locale.TSafeHTML(lang, "cmd.panel_list_warned_line",
			locale.Mention(w.UserID, h.userLabel(ctx, groupID, w.UserID)), w.Count))
	}
	return out
}

func (h *Handler) exemptLines(ctx context.Context, lang locale.Lang, groupID int64) []string {
	ids, err := h.settings.ListExemptions(ctx, groupID)
	if err != nil {
		h.log.Warn("lists: ListExemptions failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	out := make([]string, 0, len(ids))
	for _, e := range ids {
		out = append(out, locale.TSafeHTML(lang, "cmd.panel_list_user_line",
			locale.Mention(e.UserID, h.userLabel(ctx, groupID, e.UserID)), e.UserID))
		if len(out) >= listedUsersLimit {
			break
		}
	}
	return out
}

func (h *Handler) noteLines(ctx context.Context, groupID int64) []string {
	if h.mongo == nil {
		return nil
	}
	notes, err := h.mongo.ListNotes(ctx, groupID)
	if err != nil {
		h.log.Warn("lists: ListNotes failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	out := make([]string, 0, len(notes))
	for _, n := range notes {
		out = append(out, "• <code>"+escapeListText(n.Trigger)+"</code>")
		if len(out) >= listedUsersLimit {
			break
		}
	}
	return out
}

// settingListLines renders the two plain allowlists that live directly on
// Settings rather than in a collection of their own.
func (h *Handler) settingListLines(ctx context.Context, groupID int64, which string) []string {
	snap, err := h.settings.Get(ctx, groupID)
	if err != nil {
		h.log.Warn("lists: settings read failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	var values []string
	if which == "forward" {
		values = snap.Settings.AllowedForwardSources
	} else {
		values = snap.Settings.AllowedUsernames
	}
	out := make([]string, 0, len(values))
	for _, v := range values {
		out = append(out, "• <code>"+escapeListText(v)+"</code>")
		if len(out) >= listedUsersLimit {
			break
		}
	}
	return out
}

func (h *Handler) scheduledPostLines(ctx context.Context, lang locale.Lang, groupID int64) []string {
	if h.pg == nil {
		return nil
	}
	posts, err := h.pg.ListScheduledPosts(ctx, groupID)
	if err != nil {
		h.log.Warn("lists: ListScheduledPosts failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	out := make([]string, 0, len(posts))
	for _, p := range posts {
		out = append(out, locale.TSafeHTML(lang, "cmd.panel_list_post_line",
			p.ID, formatGroupDateTime(lang, p.NextRunAt), p.Status))
		if len(out) >= listedUsersLimit {
			break
		}
	}
	return out
}

// escapeListText keeps arbitrary group content (a filter word, a note name)
// from breaking the HTML around it. These strings are typed by admins and
// land inside <code> tags.
func escapeListText(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}
