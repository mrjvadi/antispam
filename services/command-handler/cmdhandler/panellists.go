package cmdhandler

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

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
//
// The cap is now always ANNOUNCED (2026-09-03 audit fix). It used to be
// silent: a group with 200 banned users saw exactly 30 rows with nothing
// on the screen saying so, which reads as "the bot has lost the rest"
// rather than "this page is capped." Every builder below runs its output
// through truncateListLines, so no list can be trimmed without the reader
// being told.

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
//
// Alone marks an entry that gets its own row instead of sharing one with
// its neighbor — the 2026-08-29 redesign's «پاسخ‌های خودکار» and «پست
// زمان‌بندی‌شده» rows, matching the user's spec exactly (every other row is
// an explicit A|B pair; these two are not).
type listEntry struct {
	Route    string
	LabelKey string
	TitleKey string
	Alone    bool
	Lines    func(h *Handler, ctx context.Context, lang locale.Lang, groupID int64) []string
}

// listMenu is the menu in the exact order/pairing the 2026-08-29 spec gives:
//
//	مالکین | مدیران
//	اعضای ویژه | کلمات فیلتر
//	سکوت شده‌ها | بن شده‌ها
//	لیست معاف | لیست اخطار
//	پاسخ‌های خودکار
//	یوزرنیم مجاز | فروراد مجاز
//	پست زمان‌بندی شده
var listMenu = []listEntry{
	{Route: panelRouteListOwners, LabelKey: "cmd.panel_list_owners", TitleKey: "cmd.panel_list_owners_title",
		Lines: func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.chatMemberLines(ctx, lang, g, "creator")
		}},
	{Route: panelRouteListAdmins, LabelKey: "cmd.panel_list_admins", TitleKey: "cmd.panel_list_admins_title",
		Lines: func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.chatMemberLines(ctx, lang, g, "administrator")
		}},
	{Route: panelRouteListVIPs, LabelKey: "cmd.panel_list_vips", TitleKey: "cmd.panel_list_vips_title",
		Lines: func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.vipLines(ctx, lang, g)
		}},
	{Route: panelRouteListFilters, LabelKey: "cmd.panel_list_filters", TitleKey: "cmd.panel_list_filters_title",
		Lines: func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.filterLines(ctx, lang, g)
		}},
	{Route: panelRouteListMuted, LabelKey: "cmd.panel_list_muted", TitleKey: "cmd.panel_list_muted_title",
		Lines: func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.mutedLines(ctx, lang, g)
		}},
	{Route: panelRouteListBanned, LabelKey: "cmd.panel_list_banned", TitleKey: "cmd.panel_list_banned_title",
		Lines: func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.bannedLines(ctx, lang, g)
		}},
	{Route: panelRouteListExempt, LabelKey: "cmd.panel_list_exempt", TitleKey: "cmd.panel_list_exempt_title",
		Lines: func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.exemptLines(ctx, lang, g)
		}},
	{Route: panelRouteListWarned, LabelKey: "cmd.panel_list_warned", TitleKey: "cmd.panel_list_warned_title",
		Lines: func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.warnedLines(ctx, lang, g)
		}},
	{Route: panelRouteListNotes, LabelKey: "cmd.panel_list_notes", TitleKey: "cmd.panel_list_notes_title", Alone: true,
		Lines: func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.noteLines(ctx, lang, g)
		}},
	{Route: panelRouteListUserOK, LabelKey: "cmd.panel_list_user_allowed", TitleKey: "cmd.panel_list_user_allowed_title",
		Lines: func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.settingListLines(ctx, lang, g, "username")
		}},
	{Route: panelRouteListFwdOK, LabelKey: "cmd.panel_list_fwd_allowed", TitleKey: "cmd.panel_list_fwd_allowed_title",
		Lines: func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.settingListLines(ctx, lang, g, "forward")
		}},
	{Route: panelRouteListSchedule, LabelKey: "cmd.panel_list_scheduled", TitleKey: "cmd.panel_list_scheduled_title", Alone: true,
		Lines: func(h *Handler, ctx context.Context, lang locale.Lang, g int64) []string {
			return h.scheduledPostLines(ctx, lang, g)
		}},
}

// listsStatsQueryTimeout bounds the live-count fan-out below — same
// reasoning as dashboard.go's dashboardQueryTimeout: an unreachable
// Postgres/Mongo must never block لیست‌ها from opening, it should just show
// 0 for whichever count it could not reach in time.
const listsStatsQueryTimeout = 4 * time.Second

// listsStat is one line of the لیست‌ها stats header: a label and the real,
// live count behind it (2026-08-29 redesign — "بخش لیست‌ها" always shows
// the group's actual current totals, not a static template).
type listsStat struct {
	labelKey string
	count    int64
}

// renderListsStatsBody computes the ten live counts the spec's stats header
// shows, fanned out concurrently exactly like dashboard.go's
// renderDashboard — every source here is a query this package already had
// (or, for muted/banned/warned, a plain COUNT(*) sibling added next to the
// existing bounded List* query it mirrors) rather than a new access
// pattern.
//
// "کانال ویژه" (special channel) is this group's forced-join channel
// (Settings.ForcedJoinChannel) — the only single-channel setting this
// project has; it reads as 1 when configured, 0 otherwise, the same
// "presence, not a list" shape Rose/DigiAnti-style bots call a group's
// "forced sub channel."
func (h *Handler) renderListsStatsBody(ctx context.Context, lang locale.Lang, groupID int64) string {
	ctx, cancel := context.WithTimeout(ctx, listsStatsQueryTimeout)
	defer cancel()

	var owners, admins, vips, muted, banned, warned, exempt, filters, specialChannel, notes int64
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		members, err := h.getChatAdministrators(ctx, groupID)
		if err != nil {
			h.log.Warn("lists stats: getChatAdministrators failed", logger.Error(err), logger.Int64("group_id", groupID))
			return
		}
		for _, m := range members {
			if m.IsBot {
				continue
			}
			switch m.Status {
			case "creator":
				owners++
			case "administrator":
				admins++
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		if v, err := h.settings.ListVIPs(ctx, groupID); err == nil {
			vips = int64(len(v))
		} else {
			h.log.Warn("lists stats: ListVIPs failed", logger.Error(err), logger.Int64("group_id", groupID))
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		if v, err := h.settings.ListFilters(ctx, groupID); err == nil {
			filters = int64(len(v))
		} else {
			h.log.Warn("lists stats: ListFilters failed", logger.Error(err), logger.Int64("group_id", groupID))
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		if v, err := h.settings.ListExemptions(ctx, groupID); err == nil {
			exempt = int64(len(v))
		} else {
			h.log.Warn("lists stats: ListExemptions failed", logger.Error(err), logger.Int64("group_id", groupID))
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		if h.mongo == nil {
			return
		}
		if v, err := h.mongo.ListNotes(ctx, groupID); err == nil {
			notes = int64(len(v))
		} else {
			h.log.Warn("lists stats: ListNotes failed", logger.Error(err), logger.Int64("group_id", groupID))
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		if h.pg == nil {
			return
		}
		if v, err := h.pg.CountActiveMutes(ctx, groupID); err == nil {
			muted = v
		} else {
			h.log.Warn("lists stats: CountActiveMutes failed", logger.Error(err), logger.Int64("group_id", groupID))
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		if h.pg == nil {
			return
		}
		// Global, same scope as ListBlacklist/بن‌شده‌ها itself — the
		// blacklist has no group_id of its own (see ListBlacklist's own
		// doc comment).
		if v, err := h.pg.CountActiveBlacklist(ctx); err == nil {
			banned = v
		} else {
			h.log.Warn("lists stats: CountActiveBlacklist failed", logger.Error(err))
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		if h.pg == nil {
			return
		}
		if v, err := h.pg.CountWarnedUsers(ctx, groupID); err == nil {
			warned = v
		} else {
			h.log.Warn("lists stats: CountWarnedUsers failed", logger.Error(err), logger.Int64("group_id", groupID))
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		snap, err := h.settings.Get(ctx, groupID)
		if err != nil {
			h.log.Warn("lists stats: settings read failed", logger.Error(err), logger.Int64("group_id", groupID))
			return
		}
		if snap.Settings.ForcedJoinChannel != "" {
			specialChannel = 1
		}
	}()
	wg.Wait()

	return formatListsStats(lang, owners, admins, vips, muted, banned, warned, exempt, filters, specialChannel, notes)
}

// formatListsStats is the pure formatting half of renderListsStatsBody,
// pulled apart from the live fan-out above so the spec's exact stat
// order/labels are unit-testable with plain int64s — no Handler, no
// context, no DB.
func formatListsStats(lang locale.Lang, owners, admins, vips, muted, banned, warned, exempt, filters, specialChannel, notes int64) string {
	stats := []listsStat{
		{"cmd.panel_list_owners", owners},
		{"cmd.panel_list_admins", admins},
		{"cmd.panel_list_vips", vips},
		{"cmd.panel_list_muted", muted},
		{"cmd.panel_list_banned", banned},
		{"cmd.panel_list_warned", warned},
		{"cmd.panel_list_exempt", exempt},
		{"cmd.panel_list_filters", filters},
		{"cmd.panel_lists_stat_special_channel", specialChannel},
		{"cmd.panel_list_notes", notes},
	}
	lines := make([]string, 0, len(stats))
	for _, s := range stats {
		lines = append(lines, fmt.Sprintf(locale.TPlain(lang, "cmd.panel_lists_stat_line"), locale.TPlain(lang, s.labelKey), s.count))
	}
	return strings.Join(lines, "\n")
}

// buildListsMenuRows is the pure row-pairing half of renderListsMenu,
// pulled apart so the spec's exact A|B pairing (and which entries stand
// alone — see listEntry.Alone) is unit-testable with no Handler/DB
// involved.
func buildListsMenuRows(lang locale.Lang) [][]inlineButton {
	rows := make([][]inlineButton, 0, len(listMenu))
	for i := 0; i < len(listMenu); {
		e := listMenu[i]
		row := []inlineButton{{Text: locale.TPlain(lang, e.LabelKey), CallbackData: e.Route}}
		i++
		if !e.Alone && i < len(listMenu) && !listMenu[i].Alone {
			row = append(row, inlineButton{Text: locale.TPlain(lang, listMenu[i].LabelKey), CallbackData: listMenu[i].Route})
			i++
		}
		rows = append(rows, row)
	}
	return rows
}

// renderListsMenu draws the live stats header (2026-08-29 redesign) plus
// the twelve entries below it, in the spec's exact row pairing (see
// listEntry.Alone).
func (h *Handler) renderListsMenu(ctx context.Context, lang locale.Lang, groupID int64) (text, replyMarkup string) {
	rows := buildListsMenuRows(lang)
	rows = append(rows, []inlineButton{{
		Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteHome,
		Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back"),
	}})
	statsBody := h.renderListsStatsBody(ctx, lang, groupID)
	return locale.T(lang, "cmd.panel_lists_title", statsBody), marshalKeyboard(rows)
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
//
// The ones naming users resolve their whole page of labels in one
// concurrent pass (h.userLabels, parallel.go) rather than calling userLabel
// once per line in sequence. userLabel is backed by the Redis-cached
// getChatMemberInfo, but a cold cache — the normal state the first time an
// admin opens لیست‌ها after a restart — meant listedUsersLimit (30)
// back-to-back live Bot API calls on one JetStream processing slot, up to
// 30 × the 10s http.Client timeout, ten times CMD_ACK_WAIT. Truncation to
// listedUsersLimit now happens BEFORE the lookups instead of via a break
// inside the render loop, so the trimmed-off entries cost nothing at all;
// the rendered lines, their order, and their id-fallback behavior are
// unchanged.

// truncateListLines is the one place لیست‌ها enforces — and admits to —
// its per-page cap. lines may be longer than listedUsersLimit (the caller
// built everything it had); anything past the cap is dropped and replaced
// by a single explicit notice, so a trimmed page can never be mistaken for
// a complete one. moreKnown lets a caller that could only ever fetch a
// bounded window (the Postgres-backed lists, which ask for limit+1 rows
// purely to learn whether a next row exists) report truncation without
// materializing the whole table.
func truncateListLines(lang locale.Lang, lines []string, moreKnown bool) []string {
	if len(lines) <= listedUsersLimit && !moreKnown {
		return lines
	}
	if len(lines) > listedUsersLimit {
		lines = lines[:listedUsersLimit]
	}
	// locale.T, not TPlain: this line lands in the message BODY next to the
	// TSafeHTML-rendered rows above it, not on a button.
	return append(lines, locale.T(lang, "cmd.panel_list_truncated", listedUsersLimit))
}

// pgListWindow is the row count the Postgres-backed lists request: one
// more than they will ever show, so len(rows) > listedUsersLimit answers
// "is there anything past this page?" without a second COUNT query.
const pgListWindow = listedUsersLimit + 1

func (h *Handler) chatMemberLines(ctx context.Context, lang locale.Lang, groupID int64, status string) []string {
	admins, err := h.getChatAdministrators(ctx, groupID)
	if err != nil {
		h.log.Warn("lists: getChatAdministrators failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	// No early break: getChatAdministrators is a single already-completed
	// call, so building every matching line costs nothing extra and lets
	// truncateListLines see the real total.
	var out []string
	for _, a := range admins {
		if a.Status != status || a.IsBot {
			continue
		}
		out = append(out, locale.TSafeHTML(lang, "cmd.panel_list_user_line",
			locale.Mention(a.UserID, a.Name), a.UserID))
	}
	return truncateListLines(lang, out, false)
}

func (h *Handler) vipLines(ctx context.Context, lang locale.Lang, groupID int64) []string {
	vips, err := h.settings.ListVIPs(ctx, groupID)
	if err != nil {
		h.log.Warn("lists: ListVIPs failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	truncated := len(vips) > listedUsersLimit
	if truncated {
		vips = vips[:listedUsersLimit]
	}
	ids := make([]int64, len(vips))
	for i, v := range vips {
		ids[i] = v.UserID
	}
	labels := h.userLabels(ctx, groupID, ids)
	out := make([]string, 0, len(vips))
	for i, v := range vips {
		out = append(out, locale.TSafeHTML(lang, "cmd.panel_list_user_line",
			locale.Mention(v.UserID, labels[i]), v.UserID))
	}
	return truncateListLines(lang, out, truncated)
}

func (h *Handler) filterLines(ctx context.Context, lang locale.Lang, groupID int64) []string {
	filters, err := h.settings.ListFilters(ctx, groupID)
	if err != nil {
		h.log.Warn("lists: ListFilters failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	out := make([]string, 0, len(filters))
	for _, f := range filters {
		out = append(out, "• <code>"+escapeListText(f.Trigger)+"</code>")
	}
	return truncateListLines(lang, out, false)
}

func (h *Handler) mutedLines(ctx context.Context, lang locale.Lang, groupID int64) []string {
	if h.pg == nil {
		return nil
	}
	mutes, err := h.pg.ListActiveMutes(ctx, groupID, pgListWindow)
	if err != nil {
		h.log.Warn("lists: ListActiveMutes failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	truncated := len(mutes) > listedUsersLimit
	if truncated {
		mutes = mutes[:listedUsersLimit]
	}
	ids := make([]int64, len(mutes))
	for i, m := range mutes {
		ids[i] = m.UserID
	}
	labels := h.userLabels(ctx, groupID, ids)
	out := make([]string, 0, len(mutes))
	for i, m := range mutes {
		out = append(out, locale.TSafeHTML(lang, "cmd.panel_list_user_line",
			locale.Mention(m.UserID, labels[i]), m.UserID))
	}
	return truncateListLines(lang, out, truncated)
}

func (h *Handler) bannedLines(ctx context.Context, lang locale.Lang, groupID int64) []string {
	if h.pg == nil {
		return nil
	}
	entries, err := h.pg.ListBlacklist(ctx, pgListWindow)
	if err != nil {
		h.log.Warn("lists: ListBlacklist failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	truncated := len(entries) > listedUsersLimit
	if truncated {
		entries = entries[:listedUsersLimit]
	}
	ids := make([]int64, len(entries))
	for i, e := range entries {
		ids[i] = e.UserID
	}
	labels := h.userLabels(ctx, groupID, ids)
	out := make([]string, 0, len(entries))
	for i, e := range entries {
		out = append(out, locale.TSafeHTML(lang, "cmd.panel_list_user_line",
			locale.Mention(e.UserID, labels[i]), e.UserID))
	}
	return truncateListLines(lang, out, truncated)
}

func (h *Handler) warnedLines(ctx context.Context, lang locale.Lang, groupID int64) []string {
	if h.pg == nil {
		return nil
	}
	warned, err := h.pg.ListWarnedUsers(ctx, groupID, pgListWindow)
	if err != nil {
		h.log.Warn("lists: ListWarnedUsers failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	truncated := len(warned) > listedUsersLimit
	if truncated {
		warned = warned[:listedUsersLimit]
	}
	ids := make([]int64, len(warned))
	for i, w := range warned {
		ids[i] = w.UserID
	}
	labels := h.userLabels(ctx, groupID, ids)
	out := make([]string, 0, len(warned))
	for i, w := range warned {
		out = append(out, locale.TSafeHTML(lang, "cmd.panel_list_warned_line",
			locale.Mention(w.UserID, labels[i]), w.Count))
	}
	return truncateListLines(lang, out, truncated)
}

func (h *Handler) exemptLines(ctx context.Context, lang locale.Lang, groupID int64) []string {
	ids, err := h.settings.ListExemptions(ctx, groupID)
	if err != nil {
		h.log.Warn("lists: ListExemptions failed", logger.Error(err), logger.Int64("group_id", groupID))
		return nil
	}
	truncated := len(ids) > listedUsersLimit
	if truncated {
		ids = ids[:listedUsersLimit]
	}
	userIDs := make([]int64, len(ids))
	for i, e := range ids {
		userIDs[i] = e.UserID
	}
	labels := h.userLabels(ctx, groupID, userIDs)
	out := make([]string, 0, len(ids))
	for i, e := range ids {
		out = append(out, locale.TSafeHTML(lang, "cmd.panel_list_user_line",
			locale.Mention(e.UserID, labels[i]), e.UserID))
	}
	return truncateListLines(lang, out, truncated)
}

func (h *Handler) noteLines(ctx context.Context, lang locale.Lang, groupID int64) []string {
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
	}
	return truncateListLines(lang, out, false)
}

// settingListLines renders the two plain allowlists that live directly on
// Settings rather than in a collection of their own.
func (h *Handler) settingListLines(ctx context.Context, lang locale.Lang, groupID int64, which string) []string {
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
	}
	return truncateListLines(lang, out, false)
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
	}
	return truncateListLines(lang, out, false)
}

// escapeListText keeps arbitrary group content (a filter word, a note name)
// from breaking the HTML around it. These strings are typed by admins and
// land inside <code> tags.
func escapeListText(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}
