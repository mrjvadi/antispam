// Package cmdhandler's superpanel.go: a bot-owner/developer surface,
// separate from /panel entirely. At the user's request ("قفل‌های که برای
// ادمین اصلی ربات هست رو داخل این پنل نباید بزاری"), settings a group's
// own admins must never see or flip (currently: cross-group spam
// correlation, dry-run mode — see the removed advToggles entries in
// panel.go) get their own picker+toggle screen, reachable only via a
// private "/superpanel" DM. Authorization is two-tiered: SUPER_ADMIN_IDS
// (env, the root tier, always trusted even if the database is
// unreachable) plus a mongo-backed "super_admins" collection the root tier
// grants/revokes via /addsuperadmin, /removesuperadmin, and this surface's
// own admin-list screen — never a groupsettings permission bit, since this
// isn't a group capability at all.
//
// Layered on top of the exact same primitives /panel and پنل‌پی‌وی already
// use — inlineButton, marshalKeyboard, renderToggleSectionPage,
// toggleButtonStyle/toggleIconCustomEmojiID, panelEditAction/
// panelCloseAction/answerPanelCallback — never a fourth parallel
// mechanism. The one new idea is rewriteMarkupForSuperPanel, the exact
// counterpart of panelpv.go's rewriteMarkupForPV: renderToggleSectionPage
// stays completely unaware this surface exists, the same way it stays
// unaware PV panels exist.
package cmdhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// superPanelCallbackPrefix must match dispatcher's own copy exactly (see
// panelCallbackPrefix's identical doc comment) — dispatcher recognizes
// which callback_query updates to forward as a PanelCallbackEvent by this
// same prefix.
const superPanelCallbackPrefix = "sap:"

// superPanelPickRoute re-renders the group picker; superPanelCloseRoute
// deletes the panel message; superPanelAdminsRoute lists the DB-granted
// super admins (see AddSuperAdmin/superAdminsCollection — the root env
// tier never appears here, it isn't stored). None of the three carry a
// group id — unlike the per-group toggle screen, there's nothing
// group-specific about any of them.
const (
	superPanelPickRoute = "sap:pick"
	// superPanelGroupsRoute is the group-list sub-page split out of the
	// old flat home screen (see renderSuperAdminPicker's doc comment).
	superPanelGroupsRoute = "sap:groups"
	superPanelCloseRoute  = "sap:close"
	superPanelAdminsRoute = "sap:admins"
	// superPanelHelpRoute shows the /global* commands' syntax — inline
	// buttons can't take free-text input (a target user id, a reason, a
	// title), so ban/unban/mute/unmute/exempt/title stay real DM commands;
	// this screen is what makes them discoverable from the panel itself.
	superPanelHelpRoute = "sap:help"
	// superPanelAdminRemovePrefix + a numeric user id removes one DB-granted
	// super admin — root-tier only, re-checked at press time via
	// isRootSuperAdmin, never trusting that the button was only ever shown
	// to a root admin in the first place.
	superPanelAdminRemovePrefix = "sap:admins:rm:"
)

// superToggles is /panel's advToggles, minus everything else: the two
// settings deliberately pulled out of the group-facing panel because
// they're a bot-owner/developer decision, not a group admin's — see
// panel.go's advToggles comment.
var superToggles = func() []panelToggle {
	base := []panelToggle{
		{"cross_group", "cmd.panel_toggle_cross_group",
			func(s groupsettings.Settings) bool { return s.CrossGroupEnabled },
			func(s *groupsettings.Settings, v bool) { s.CrossGroupEnabled = v }},
		{"dry_run", "cmd.panel_toggle_dry_run",
			func(s groupsettings.Settings) bool { return s.DryRunEnabled },
			func(s *groupsettings.Settings, v bool) { s.DryRunEnabled = v }},
	}
	// ownerToggles moved out of a group's own /panel 2026-08-22: the tabchi
	// honeypot and cross-group pattern sharing both act across every group
	// the bot serves, so a single group's admin flipping them changes how
	// the bot behaves in groups they have nothing to do with. Defined in
	// panel.go beside the other toggle tables; rendered here.
	return append(base, ownerToggles...)
}()

func findSuperToggle(key string) *panelToggle {
	for i := range superToggles {
		if superToggles[i].Key == key {
			return &superToggles[i]
		}
	}
	return nil
}

// parseSuperAdminIDs parses "123,456" → {123:{}, 456:{}}, same shape and
// same comma-separated-int64 convention as eventsmanager's own
// parseWhitelist (BOT_WHITELIST_IDS) — not shared cross-package since it's
// two lines and each package's whitelist means something different.
func parseSuperAdminIDs(raw string) map[int64]struct{} {
	ids := map[int64]struct{}{}
	for _, s := range strings.Split(raw, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if id, err := commands.ParseInt(s, 10, 64); err == nil {
			ids[id] = struct{}{}
		}
	}
	return ids
}

// isRootSuperAdmin checks only the env-configured root tier — the sole
// gate for granting/revoking a DB-stored super admin (a DB-stored admin
// cannot itself grant another, keeping "who can grant admin power" a
// single, config-controlled set rather than an open chain).
func (h *Handler) isRootSuperAdmin(userID int64) bool {
	_, ok := h.rootSuperAdminIDs[userID]
	return ok
}

// isSuperAdmin is the full authorization check for /superpanel itself:
// root tier (fast, no DB) or a DB-granted admin (mongo.IsSuperAdmin).
//
// Investigated 2026-09-08 for a Redis cache-aside layer (Bucket A audit
// follow-up) and deliberately left uncached. Every call site was read in
// full: globalCommandPreamble (globaladmin.go, gates every /global*
// command), superpanel.go's own callback routes (sap:admins list/remove),
// panelpv.go's viewerIsSuperAdmin check (one per PV panel button press),
// settingscommand.go's /setup admin-mismatch fallback (only reached when a
// live-Telegram admin resync already failed), handleUserbotloginCommand
// (userbotlogin.go), and mayTitleTarget's /settitle guard (titles.go).
// Every single one of them fires once per human-initiated command
// invocation or button press by a bot-owner-tier operator — there is no
// per-message or per-join path here at all, unlike IsVerified/GetGlobalTitle
// above. The whole fleet's combined call volume across all seven sites is
// bounded by how fast a handful of privileged humans can type commands or
// tap buttons, not by ordinary group traffic — nowhere near hot enough to
// justify a cache. mongo.IsSuperAdmin is also the authorization gate
// itself (unlike GetGlobalTitle's cosmetic display value), so caching it
// would add a second place (invalidation on AddSuperAdmin/RemoveSuperAdmin)
// that must never drift, for a call site that costs essentially nothing to
// leave direct. Conclusion: real complexity for negligible benefit — left
// as a direct mongo.IsSuperAdmin call, matching this task's Bucket B
// reasoning.
func (h *Handler) isSuperAdmin(ctx context.Context, userID int64) (bool, error) {
	if h.isRootSuperAdmin(userID) {
		return true, nil
	}
	return h.mongo.IsSuperAdmin(ctx, userID)
}

// parseSuperPanelCallback splits a "sap:<group_id>:<action>" callback_data
// — action is "home" or "tg:<toggle_key>". superPanelPickRoute/
// superPanelCloseRoute (neither carries a group id) must be checked by the
// caller first, exactly like panelpv.go's "pnv:pick" is checked before
// parsePVCallback.
func parseSuperPanelCallback(data string) (groupID int64, action string, ok bool) {
	rest, ok := strings.CutPrefix(data, superPanelCallbackPrefix)
	if !ok {
		return 0, "", false
	}
	idStr, action, ok := strings.Cut(rest, ":")
	if !ok {
		return 0, "", false
	}
	id, err := commands.ParseInt(idStr, 10, 64)
	if err != nil {
		return 0, "", false
	}
	return id, action, true
}

// rewriteMarkupForSuperPanel rewrites renderToggleSectionPage's plain
// "pnl:..." callback_data into this surface's own "sap:..." scheme — the
// exact counterpart of panelpv.go's rewriteMarkupForPV. The toggle
// prefix's Back button always points at panelRouteHome (renderToggleSectionPage
// has no idea a super-admin surface exists, same as it has no idea PV
// panels exist), which here means "back to the group picker," not /panel's
// own home.
func rewriteMarkupForSuperPanel(markup string, groupID int64) string {
	var kb inlineKeyboard
	if err := json.Unmarshal([]byte(markup), &kb); err != nil {
		return markup
	}
	for i := range kb.InlineKeyboard {
		for j := range kb.InlineKeyboard[i] {
			btn := &kb.InlineKeyboard[i][j]
			switch {
			case btn.CallbackData == panelRouteHome:
				btn.CallbackData = superPanelPickRoute
			case strings.HasPrefix(btn.CallbackData, panelTogglePrefix):
				btn.CallbackData = fmt.Sprintf("%s%d:%s", superPanelCallbackPrefix, groupID, strings.TrimPrefix(btn.CallbackData, panelCallbackPrefix))
			}
		}
	}
	return marshalKeyboard(kb.InlineKeyboard)
}

// resolveGroupLabel resolves a group's display label for any super-admin
// picker — a live title, falling back to the numeric id, same convention
// as renderPVPicker.
func (h *Handler) resolveGroupLabel(ctx context.Context, lang locale.Lang, groupID int64) string {
	label := locale.TPlain(lang, "cmd.panelpv_group_fallback", groupID)
	if title, err := h.getChatTitle(ctx, groupID); err == nil && strings.TrimSpace(title) != "" {
		label = title
	}
	return label
}

// superAdminGroupRow builds one group's row for any super-admin picker: a
// single button opening the group's FULL panel (panelpv.go's
// "pnv:<id>:home" scheme — the exact same rendering a real group admin's
// own PV session uses, authorized here via isSuperAdmin instead of
// CanManageSettings, see handlePanelCallbackPV). 2026-08-25 fix ("تمام
// تنظیمات هر گروه باید وقتی روش زدم بیاد نه این که بغلش بنویس تنظیمات
// ویژه"): this used to be two buttons per row — the full panel, plus a
// second "تنظیمات ویژه" button for this group's super-admin-only settings
// (cross_group/dry_run) — which the user found confusing. The special-
// settings entry point now lives inside the opened panel itself (see
// panelpv.go's addSuperAdminSettingsButton), so one tap gets a super
// admin everything, in one place, instead of a second unexplained button
// sitting next to the group name.
func (h *Handler) superAdminGroupRow(ctx context.Context, lang locale.Lang, groupID int64) []inlineButton {
	return []inlineButton{
		{Text: h.resolveGroupLabel(ctx, lang, groupID), CallbackData: fmt.Sprintf("%s%d:home", panelCallbackPrefixPV, groupID)},
	}
}

// superAdminGroupRows is superAdminGroupRow for a whole page of groups at
// once, and is what every picker in this package should call: it resolves
// all the labels concurrently (groupLabels, parallel.go) instead of paying
// one live, uncached getChat round trip per row in sequence.
//
// resolveGroupLabel's getChatTitle has no cache of its own (unlike
// getChatMemberInfo, which is Redis-backed), so the old row-by-row loop
// cost a full Bot API call per group on EVERY render — at the 10s
// http.Client timeout in handler.go that is up to 120s for one
// twelve-row page, four times CMD_ACK_WAIT, on a single JetStream
// processing slot. Row order is unchanged: labels come back indexed by
// their input position, so this renders exactly what the loop did.
func (h *Handler) superAdminGroupRows(ctx context.Context, lang locale.Lang, groupIDs []int64) [][]inlineButton {
	labels := h.groupLabels(ctx, lang, groupIDs)
	rows := make([][]inlineButton, 0, len(groupIDs))
	for i, id := range groupIDs {
		rows = append(rows, []inlineButton{
			{Text: labels[i], CallbackData: fmt.Sprintf("%s%d:home", panelCallbackPrefixPV, id)},
		})
	}
	return rows
}

// renderSuperAdminPicker is /superpanel's real home screen: a small fixed
// 2-column grid of system-wide functions, mirroring /panel's own home
// (panel.go's handlePanelCommand) instead of the flat, ever-growing list
// this screen used to be. Found via a 2026-08-25 UX audit ("پنل ادمین
// اصلی UX افتضاح داره"): the old version put one row per known group
// (up to pvGroupPickerLimit=20) ahead of the six fixed admin functions, so
// a root admin had to scroll past every group just to reach the dashboard
// or feature switches. The group list now lives on its own page behind
// "📁 گروه‌ها" (superPanelGroupsRoute/renderSuperAdminGroupPicker) — this
// screen is O(1) regardless of fleet size.
func (h *Handler) renderSuperAdminPicker(lang locale.Lang) (text, markup string) {
	rows := [][]inlineButton{
		{
			{Text: locale.TPlain(lang, "cmd.superpanel_groups_btn"), CallbackData: superPanelGroupsRoute},
			{Text: locale.TPlain(lang, "cmd.superpanel_dashboard_btn"), CallbackData: superPanelDashboardRoute},
		},
		{
			{Text: locale.TPlain(lang, "cmd.superpanel_features_btn"), CallbackData: superPanelFeaturesRoute},
			{Text: locale.TPlain(lang, "cmd.superpanel_admins_btn"), CallbackData: superPanelAdminsRoute},
		},
		{
			{Text: locale.TPlain(lang, "cmd.superpanel_tabchi_btn"), CallbackData: superPanelTabchiRoute},
			{Text: locale.TPlain(lang, "cmd.superpanel_gpatterns_btn"), CallbackData: superPanelGlobalPatternsRoute},
		},
		{{Text: locale.TPlain(lang, "cmd.superpanel_globalcmds_btn"), CallbackData: superPanelHelpRoute}},
		{{
			Text: locale.TPlain(lang, "cmd.panel_close"), CallbackData: superPanelCloseRoute,
			Style: navButtonStyle("close"), IconCustomEmojiID: navButtonIconCustomEmojiID("close"),
		}},
	}
	return locale.T(lang, "cmd.superpanel_group_title"), marshalKeyboard(rows)
}

// renderSuperAdminGroupPicker is the group-list sub-page split out of the
// old renderSuperAdminPicker (see that function's own comment) — every
// group the bot knows about (has ever had /setup run in it — see
// groupsettings.ListAllGroupIDs), with a Back button to the real home
// instead of the Close button the combined screen used to end with (this
// is now a sub-page, not the top of the surface).
// superAdminGroupsPageSize bounds one group-picker page — same 12-row
// convention as /panel's own toggle pages (panelToggleRowsPerPage).
const superAdminGroupsPageSize = 12

// superPanelGroupsPageRoute builds "sap:groups:<page>" — the old flat
// picker had a hardcoded pvGroupPickerLimit=20 with no way to see any
// group past it at all (2026-08-25 fix: "وقتی که گروه‌ها رو میزنم بقیه‌ی
// گروه‌ها رو نمیاره" — tapping گروه‌ها never showed groups past the
// limit). Paginating properly means every known group is reachable, not
// just the first 20.
func superPanelGroupsPageRoute(page int) string {
	return fmt.Sprintf("%s:%d", superPanelGroupsRoute, page)
}

// listAllKnownGroupIDs merges groupsettings.ListAllGroupIDs (Mongo
// group_settings docs, only created once /setup runs) with
// h.pg.ListDistinctGroupIDs (Postgres bot_group_permissions, written the
// moment the bot's own membership/promotion event arrives) — 2026-08-25
// fix ("من همه‌ی گروه‌ها رو نمی‌بینم"): a group the bot was added to but
// where nobody ever ran /setup was invisible to the picker when it only
// consulted the Mongo source. Deduplicated and sorted so pagination stays
// stable across repeated calls.
func (h *Handler) listAllKnownGroupIDs(ctx context.Context) []int64 {
	seen := map[int64]struct{}{}
	var out []int64

	if ids, err := h.settings.ListAllGroupIDs(ctx); err != nil {
		h.log.Warn("superpanel: failed to list groups from mongo", logger.Error(err))
	} else {
		for _, id := range ids {
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				out = append(out, id)
			}
		}
	}

	if h.pg != nil {
		if ids, err := h.pg.ListDistinctGroupIDs(ctx); err != nil {
			h.log.Warn("superpanel: failed to list groups from postgres", logger.Error(err))
		} else {
			for _, id := range ids {
				if _, ok := seen[id]; !ok {
					seen[id] = struct{}{}
					out = append(out, id)
				}
			}
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (h *Handler) renderSuperAdminGroupPicker(ctx context.Context, lang locale.Lang, page int) (text, markup string) {
	groupIDs := h.listAllKnownGroupIDs(ctx)

	pageCount := (len(groupIDs) + superAdminGroupsPageSize - 1) / superAdminGroupsPageSize
	if page < 0 {
		page = 0
	}
	if pageCount > 0 && page >= pageCount {
		page = pageCount - 1
	}
	start := page * superAdminGroupsPageSize
	end := start + superAdminGroupsPageSize
	if end > len(groupIDs) {
		end = len(groupIDs)
	}

	rows := make([][]inlineButton, 0, end-start+2)
	rows = append(rows, h.superAdminGroupRows(ctx, lang, groupIDs[start:end])...)

	nav := make([]inlineButton, 0, 2)
	if page > 0 {
		nav = append(nav, inlineButton{Text: locale.TPlain(lang, "cmd.panel_previous_page"), CallbackData: superPanelGroupsPageRoute(page - 1), Style: navButtonStyle("prev_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("prev_page")})
	}
	if page+1 < pageCount {
		nav = append(nav, inlineButton{Text: locale.TPlain(lang, "cmd.panel_next_page"), CallbackData: superPanelGroupsPageRoute(page + 1), Style: navButtonStyle("next_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("next_page")})
	}
	if len(nav) > 0 {
		rows = append(rows, nav)
	}

	rows = append(rows, []inlineButton{{
		Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: superPanelPickRoute,
		Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back"),
	}})

	if len(groupIDs) == 0 {
		return locale.T(lang, "cmd.superpanel_no_groups"), marshalKeyboard(rows)
	}
	body := fmt.Sprintf("%s\n\n%s", locale.T(lang, "cmd.superpanel_pick_header"), fmt.Sprintf(locale.T(lang, "cmd.panel_page_label"), page+1, pageCount))
	return body, marshalKeyboard(rows)
}

// renderSuperAdminHelp is a static reference screen for the /global*
// commands (see globaladmin.go) — informational only, no live data.
func renderSuperAdminHelp(lang locale.Lang) (text, markup string) {
	rows := [][]inlineButton{
		// Global audit-log/ban-list viewers (2026-08-25 addition) live here
		// rather than on renderSuperAdminPicker's own button grid — that
		// grid is owned by another workstream and this screen is already
		// the natural "system-wide reference" landing spot for cross-fleet
		// information, see globalauditpanel.go's own doc comment.
		{
			{Text: locale.TPlain(lang, "cmd.superpanel_auditlog_btn"), CallbackData: superPanelAuditLogRoute},
			{Text: locale.TPlain(lang, "cmd.superpanel_banlist_global_btn"), CallbackData: superPanelBanListRoute},
		},
		{{
			Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: superPanelPickRoute,
			Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back"),
		}},
	}
	return locale.T(lang, "cmd.superpanel_help_text"), marshalKeyboard(rows)
}

// renderSuperAdminsList shows every DB-granted super admin (see
// AddSuperAdmin) with a remove button each — the root env tier never
// appears here, it isn't stored, and isn't removable from this UI at all
// (only by editing SUPER_ADMIN_IDS and restarting). Removal is re-gated on
// isRootSuperAdmin at press time, not here: a DB-granted admin can view
// this screen (transparency — anyone with super-admin power can see who
// else has it) but never remove from it.
func (h *Handler) renderSuperAdminsList(ctx context.Context, lang locale.Lang) (text, markup string) {
	docs, err := h.mongo.ListSuperAdmins(ctx)
	if err != nil {
		h.log.Warn("superpanel: failed to list super admins", logger.Error(err))
	}

	var lines []string
	rows := make([][]inlineButton, 0, len(docs)+1)
	for _, d := range docs {
		lines = append(lines, locale.T(lang, "cmd.superpanel_admin_line", locale.Mention(d.UserID, h.userLabel(ctx, 0, d.UserID)), d.UserID))
		rows = append(rows, []inlineButton{{
			Text: strconv.FormatInt(d.UserID, 10), CallbackData: fmt.Sprintf("%s%d", superPanelAdminRemovePrefix, d.UserID),
			Style: "danger",
		}})
	}
	body := locale.T(lang, "cmd.panel_lists_empty")
	if len(lines) > 0 {
		body = strings.Join(lines, "\n")
	}
	rows = append(rows, []inlineButton{{
		Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: superPanelPickRoute,
		Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back"),
	}})
	return locale.T(lang, "cmd.superpanel_admins_header", body), marshalKeyboard(rows)
}

// handleSuperPanelCommand is "/superpanel"'s entry point — only ever
// reached with a non-empty BotLabel, since dispatcher.
// routePrivateAdminCommand (the only path that forwards this command at
// all) sets it exclusively for private-chat invocations, same as /panel's
// own PV entry. A super-admin surface has no business announcing its own
// existence inside a group other members can read, so a stray group-typed
// "/superpanel" (still possible: routeText resolves any registered
// command) is silently dropped here rather than answered.
func (h *Handler) handleSuperPanelCommand(ctx context.Context, event models.CommandEvent) {
	botID, ok := resolveBotIDFromLabel(event.BotLabel)
	if !ok {
		return
	}
	lang := locale.DefaultLang

	allowed, err := h.isSuperAdmin(ctx, event.UserID)
	if err != nil {
		h.log.Warn("superpanel: admin check failed", logger.Error(err))
		return
	}
	if !allowed {
		reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.panel_no_permission"), BotID: botID}
		h.publishBestEffort(ctx, reply.ActionSubject(), reply)
		return
	}

	text, markup := h.renderSuperAdminPicker(lang)
	send := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text, ReplyMarkup: markup, BotID: botID, InteractivePanel: true}
	h.publishBestEffort(ctx, send.ActionSubject(), send)
}

// handleSuperPanelCallback re-checks isSuperAdmin on every single press —
// never trust that the message being clicked implies authorization, same
// reasoning panel.go's own handlePanelCallback re-checks CanManageSettings
// on every press rather than trusting whoever originally opened the panel.
func (h *Handler) handleSuperPanelCallback(ctx context.Context, event models.PanelCallbackEvent) {
	allowed, err := h.isSuperAdmin(ctx, event.UserID)
	if err != nil {
		h.log.Warn("superpanel: admin check failed", logger.Error(err))
		h.answerPanelCallback(ctx, event, "")
		return
	}
	if !allowed {
		h.answerPanelCallback(ctx, event, locale.TPlain(locale.DefaultLang, "cmd.panel_no_permission"))
		return
	}
	lang := locale.DefaultLang

	if event.Data == superPanelCloseRoute {
		h.publishPanelClose(ctx, event)
		h.answerPanelCallback(ctx, event, "")
		return
	}
	if event.Data == superPanelPickRoute {
		text, markup := h.renderSuperAdminPicker(lang)
		h.publishPanelEdit(ctx, event, lang, text, markup)
		h.answerPanelCallback(ctx, event, "")
		return
	}
	if event.Data == superPanelGroupsRoute || strings.HasPrefix(event.Data, superPanelGroupsRoute+":") {
		page := 0
		if rest, ok := strings.CutPrefix(event.Data, superPanelGroupsRoute+":"); ok {
			if p, err := commands.ParseInt(rest, 10, 64); err == nil {
				page = int(p)
			}
		}
		text, markup := h.renderSuperAdminGroupPicker(ctx, lang, page)
		h.publishPanelEdit(ctx, event, lang, text, markup)
		h.answerPanelCallback(ctx, event, "")
		return
	}
	if event.Data == superPanelHelpRoute {
		text, markup := renderSuperAdminHelp(lang)
		h.publishPanelEdit(ctx, event, lang, text, markup)
		h.answerPanelCallback(ctx, event, "")
		return
	}
	if event.Data == superPanelAdminsRoute {
		text, markup := h.renderSuperAdminsList(ctx, lang)
		h.publishPanelEdit(ctx, event, lang, text, markup)
		h.answerPanelCallback(ctx, event, "")
		return
	}
	if event.Data == superPanelDashboardRoute {
		text, markup := h.renderDashboard(ctx, lang)
		h.publishPanelEdit(ctx, event, lang, text, markup)
		h.answerPanelCallback(ctx, event, "")
		return
	}
	if event.Data == superPanelFeaturesRoute {
		text, markup := h.renderFeatureSwitches(ctx, lang)
		h.publishPanelEdit(ctx, event, lang, text, markup)
		h.answerPanelCallback(ctx, event, "")
		return
	}
	// Safe in either order — the route above is an exact match on
	// "sap:features" while a toggle is the longer "sap:features:t:<id>",
	// so neither can swallow the other. Kept adjacent for readability.
	if text, markup, toast, handled := h.handleFeatureToggleCallback(ctx, event, lang); handled {
		if text != "" {
			h.publishPanelEdit(ctx, event, lang, text, markup)
		}
		h.answerPanelCallback(ctx, event, toast)
		return
	}
	if event.Data == superPanelGlobalPatternsRoute {
		text, markup := h.renderGlobalPatterns(ctx, lang)
		h.publishPanelEdit(ctx, event, lang, text, markup)
		h.answerPanelCallback(ctx, event, "")
		return
	}
	if event.Data == superPanelTabchiRoute {
		text, markup := h.renderTabchiSuspects(ctx, lang)
		h.publishPanelEdit(ctx, event, lang, text, markup)
		h.answerPanelCallback(ctx, event, "")
		return
	}
	if text, markup, handled := h.handleGlobalAuditPanelCallback(ctx, event.Data, lang); handled {
		h.publishPanelEdit(ctx, event, lang, text, markup)
		h.answerPanelCallback(ctx, event, "")
		return
	}
	// Checked before superPanelAdminRemovePrefix below: both live under
	// "sap:", and this one's routes are the more specific of the two.
	if text, markup, toast, handled := h.handleTabchiStatusCallback(ctx, event, lang); handled {
		if text != "" {
			h.publishPanelEdit(ctx, event, lang, text, markup)
		}
		h.answerPanelCallback(ctx, event, toast)
		return
	}
	if idStr, isRemove := strings.CutPrefix(event.Data, superPanelAdminRemovePrefix); isRemove {
		if !h.isRootSuperAdmin(event.UserID) {
			h.answerPanelCallback(ctx, event, locale.TPlain(lang, "cmd.superpanel_root_only"))
			return
		}
		targetID, err := commands.ParseInt(idStr, 10, 64)
		if err != nil {
			h.answerPanelCallback(ctx, event, "")
			return
		}
		if err := h.mongo.RemoveSuperAdmin(ctx, targetID); err != nil {
			h.log.Warn("superpanel: remove admin failed", logger.Error(err))
			h.answerPanelCallback(ctx, event, locale.TPlain(lang, "cmd.panel_error"))
			return
		}
		text, markup := h.renderSuperAdminsList(ctx, lang)
		h.publishPanelEdit(ctx, event, lang, text, markup)
		h.answerPanelCallback(ctx, event, locale.TPlain(lang, "cmd.panel_updated"))
		return
	}

	groupID, action, ok := parseSuperPanelCallback(event.Data)
	if !ok {
		h.answerPanelCallback(ctx, event, "")
		return
	}

	snap, err := h.settings.Get(ctx, groupID)
	if err != nil {
		h.log.Warn("superpanel: failed to read settings", logger.Error(err))
		h.answerPanelCallback(ctx, event, "")
		return
	}

	var text, markup, toast string
	switch {
	case action == "home":
		text, markup = renderToggleSectionPage(lang, snap.Settings, "cmd.superpanel_group_settings_header", superToggles, "superpanel", 0, "")

	case strings.HasPrefix(action, "tg:"):
		key := strings.TrimPrefix(action, "tg:")
		toggle := findSuperToggle(key)
		if toggle == nil {
			h.answerPanelCallback(ctx, event, "")
			return
		}
		newVal := !toggle.Get(snap.Settings)
		after, err := h.settings.UpdateSettings(ctx, groupID, func(s *groupsettings.Settings) {
			toggle.Set(s, newVal)
		})
		if err != nil {
			h.log.Error("superpanel: toggle failed", logger.Error(err))
			h.answerPanelCallback(ctx, event, locale.TPlain(lang, "cmd.panel_error"))
			return
		}
		if err := h.auditRequired(ctx, pgstore.AuditEntry{
			GroupID:  groupID,
			ActorID:  event.UserID,
			Action:   "settings_change:" + toggle.Key,
			Reason:   fmt.Sprintf("super-admin panel toggle: %s -> %v", toggle.Key, newVal),
			Metadata: map[string]any{"field": toggle.Key, "value": newVal, "version": after.Version, "source": "superpanel"},
		}); err != nil {
			text, markup = renderToggleSectionPage(lang, after.Settings, "cmd.superpanel_group_settings_header", superToggles, "superpanel", 0, "")
			toast = auditFailureText(lang)
		}
		text, markup = renderToggleSectionPage(lang, after.Settings, "cmd.superpanel_group_settings_header", superToggles, "superpanel", 0, "")
		toast = locale.TPlain(lang, "cmd.panel_updated")

	default:
		h.answerPanelCallback(ctx, event, "")
		return
	}

	markup = rewriteMarkupForSuperPanel(markup, groupID)
	h.publishPanelEdit(ctx, event, lang, text, markup)
	h.answerPanelCallback(ctx, event, toast)
}

// handleAddSuperAdminCommand implements "/addsuperadmin <user_id>" —
// DM-only (same BotLabel gate as handleSuperPanelCommand) and root-only:
// a DB-granted admin can use /superpanel itself but can't grant another
// admin, keeping the grant chain a single config-controlled set.
func (h *Handler) handleAddSuperAdminCommand(ctx context.Context, event models.CommandEvent) {
	botID, ok := resolveBotIDFromLabel(event.BotLabel)
	if !ok {
		return
	}
	lang := locale.DefaultLang

	if !h.isRootSuperAdmin(event.UserID) {
		reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.superpanel_root_only"), BotID: botID}
		h.publishBestEffort(ctx, reply.ActionSubject(), reply)
		return
	}

	targetID, err := commands.ParseInt(strings.TrimSpace(event.Args), 10, 64)
	if err != nil || targetID <= 0 {
		reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.superpanel_addadmin_usage"), BotID: botID}
		h.publishBestEffort(ctx, reply.ActionSubject(), reply)
		return
	}

	if err := h.mongo.AddSuperAdmin(ctx, targetID, event.UserID); err != nil {
		h.log.Warn("superpanel: add admin failed", logger.Error(err))
		return
	}
	reply := models.ActionRequest{
		GroupID: event.ChatID, Action: models.ActionSendMessage,
		Reason: locale.T(lang, "cmd.superpanel_addadmin_done", locale.Mention(targetID, h.userLabel(ctx, 0, targetID))), BotID: botID,
	}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)
}

// handleRemoveSuperAdminCommand implements "/removesuperadmin <user_id>" —
// the text-command counterpart of the ❌ buttons on renderSuperAdminsList,
// for a root admin who'd rather type an id than open the picker.
func (h *Handler) handleRemoveSuperAdminCommand(ctx context.Context, event models.CommandEvent) {
	botID, ok := resolveBotIDFromLabel(event.BotLabel)
	if !ok {
		return
	}
	lang := locale.DefaultLang

	if !h.isRootSuperAdmin(event.UserID) {
		reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.superpanel_root_only"), BotID: botID}
		h.publishBestEffort(ctx, reply.ActionSubject(), reply)
		return
	}

	targetID, err := commands.ParseInt(strings.TrimSpace(event.Args), 10, 64)
	if err != nil || targetID <= 0 {
		reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.superpanel_addadmin_usage"), BotID: botID}
		h.publishBestEffort(ctx, reply.ActionSubject(), reply)
		return
	}

	if err := h.mongo.RemoveSuperAdmin(ctx, targetID); err != nil {
		h.log.Warn("superpanel: remove admin failed", logger.Error(err))
		return
	}
	reply := models.ActionRequest{
		GroupID: event.ChatID, Action: models.ActionSendMessage,
		Reason: locale.T(lang, "cmd.superpanel_removeadmin_done", locale.Mention(targetID, h.userLabel(ctx, 0, targetID))), BotID: botID,
	}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)
}
