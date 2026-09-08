package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
)

// paneladvanced.go is /panel's «تنظیمات پیشرفته» section (2026-08-29
// redesign): a live status header — every currently-enabled lock listed by
// name, the group's real warn count, and the three headline on/off
// indicators the user's spec shows — followed by the spec's own button
// grid, wired to whatever real capability already backs each label.
//
// Every real, existing advToggles toggle keeps working exactly as before
// (findToggle/renderPanelRoute's panelTogglePrefix branch is untouched);
// this file only changes how the section is LAID OUT and adds read-only
// info screens for the value-settings the spec names that have no boolean
// toggle to represent them (warn limit, forced-join channel, night mode,
// flood thresholds, max text length, the group's captured Telegram
// permissions) — see each render*Info function's own doc comment for the
// real command/field it reads.
//
// Two of the spec's eighteen labels have no real backing capability
// anywhere in this codebase (grepped hard, see each comment below) and are
// deliberately left out of the grid rather than wired to a button that
// would do nothing: «ضد خیانت» (anti-betrayal/traitor-tracking — no such
// feature exists; the closest real thing, sybil-detection's raid lockdown,
// is a fleet-wide join-flood defense with no per-user "betrayal" concept),
// and «قفل لیمیت» (lock limit — no rate-limit-style Settings field beyond
// the per-content thresholds already exposed as their own locks/buttons
// elsewhere).
//
// «سختگیرانه» (strict mode) WAS on that omitted list until 2026-09-03: the
// user's own follow-up asked for exactly DigiAnti's shape — every
// mode-capable lock's action picker (پاک کردن/اخطار/سکوت/مسدود) moved into
// one combined screen instead of auto-expanding under each lock's own
// toggle. That backing now exists (panellockmode.go's renderStrictModeSection,
// reusing the same applyLockMode/PolicySpec write every lock already had),
// so this grid gets a real route cell for it.

const (
	// panelAdvInfoPrefix + a key opens one read-only advanced-settings
	// info screen — "pnl:adv:info:<key>".
	panelAdvInfoPrefix = "pnl:adv:info:"
	// panelAdvNoticePrefix + a key answers the callback with a toast and
	// renders nothing — for a real capability that exists but is
	// deliberately not this tier's to change (see advNoticeToast).
	panelAdvNoticePrefix = "pnl:adv:notice:"

	// The prefixes below (2026-09-03) each open one *editable* advanced-
	// settings screen — the user's own complaint that most of
	// panelAdvInfoPrefix's screens were "cosmetic/display-only." Each is
	// implemented in its own file (paneladvforcedjoin.go/paneladvwarn.go/
	// paneladvnightmode.go/paneladvtextlength.go/paneladvflood.go/
	// paneladvpermissions.go) alongside the render function that owns it.
	panelAdvForcedJoinPrefix = "pnl:adv:fj:"
	panelAdvWarnPrefix       = "pnl:adv:warn:"
	panelAdvNightPrefix      = "pnl:adv:night:"
	panelAdvTextLengthPrefix = "pnl:adv:tl:"
	panelAdvFloodPrefix      = "pnl:adv:flood:"
	panelAdvPermissionPrefix = "pnl:adv:perm:"
	// panelAdvReportPrefix (2026-09-03) opens «گزارش تخلف»'s own editable
	// screen — see paneladvreport.go. Unlike the six above it does not wrap
	// an existing typed settings command: the three fields behind it are new
	// and panel-only, so the write goes straight through UpdateSettings.
	panelAdvReportPrefix = "pnl:adv:report:"
	// panelAdvCleanupPrefix (2026-09-03) opens «پاکسازی گروه»'s own
	// editable screen — see paneladvgroupcleanup.go. Also panel-only, no
	// pre-existing typed command grammar behind it.
	panelAdvCleanupPrefix = "pnl:adv:cleanup:"
)

// advGridKind distinguishes what a grid cell's button actually does.
type advGridKind int

const (
	advCellToggle advGridKind = iota
	advCellRoute
	advCellInfo
	advCellNotice
)

// advGridCell is one button in تنظیمات پیشرفته's grid. Kind decides which
// of ToggleKey/Route/Key is meaningful; LabelKey is used for every kind
// except advCellToggle, which takes its label from the toggle itself (so
// it can never drift from the same button rendered on a page-listing
// view).
type advGridCell struct {
	Kind      advGridKind
	ToggleKey string
	Route     string
	Key       string
	LabelKey  string
}

func advToggleCell(key string) advGridCell { return advGridCell{Kind: advCellToggle, ToggleKey: key} }
func advRouteCell(labelKey, route string) advGridCell {
	return advGridCell{Kind: advCellRoute, LabelKey: labelKey, Route: route}
}
func advInfoCell(labelKey, key string) advGridCell {
	return advGridCell{Kind: advCellInfo, LabelKey: labelKey, Key: key}
}
func advNoticeCell(labelKey, key string) advGridCell {
	return advGridCell{Kind: advCellNotice, LabelKey: labelKey, Key: key}
}

// advGridRows is the spec's own button layout, row by row, pair by pair —
// see this file's own doc comment for the three labels deliberately
// omitted (ضد خیانت/سختگیرانه/قفل لیمیت).
//
//	رسانه موقت                                (existing لایف‌تایم screen)
//	تایید هویت                                (احراز هویت‌/captcha toggle)
//	عضویت اجباری | اد اجباری
//	خوش‌آمد | تنظیم اخطار
//	ضد تبچی
//	قفل خودکار | پیام رگباری
//	اختیارات گروه
//	پاکسازی گروه | قفل امکانات
//	خداحافظی
//	قفل طول متن (کارکتر)
//	گزارش تخلف | پیام تکراری
//
// Extra rows after these carry real, working advToggles the spec's own
// list never named (ضد اسپم/تصاویر نامناسب/معافیت کاربران تأییدشده) — kept
// so the restructuring does not withdraw a live capability that simply
// has no slot in the user's literal list.
//
// «گزارشات» (صف بازبینی, panelRouteReviewQueue) used to have its own row
// here but moved to «هوش مصنوعی» (paneai.go's renderAIHome) per the
// user's 2026-08-29 follow-up — همون‌جوری که پیشنهادهای هوشمند already
// lived there, صف بازبینی is the same kind of admin-facing ML/heuristic
// review surface and belongs alongside it, not here.
var advGridRows = [][]advGridCell{
	{advRouteCell("cmd.panel_adv_temp_media", panelRouteLifetime)},
	{advRouteCell("cmd.panel_adv_strict_mode", panelRouteStrict)},
	{advToggleCell("captcha")},
	{advInfoCell("cmd.panel_adv_forced_join", "forced_join"), advToggleCell("forced_add")},
	{advToggleCell("welcome"), advInfoCell("cmd.panel_adv_warn_settings", "warn_settings")},
	{advInfoCell("cmd.panel_toggle_tabchi", "tabchi")},
	{advInfoCell("cmd.panel_adv_night_mode", "night_mode"), advInfoCell("cmd.panel_adv_status_flood", "flood")},
	{advInfoCell("cmd.panel_adv_group_permissions", "group_permissions")},
	{advInfoCell("cmd.panel_adv_group_cleanup", "group_cleanup"), advNoticeCell("cmd.panel_adv_feature_lock", "feature_lock")},
	{advToggleCell("goodbye")},
	{advInfoCell("cmd.panel_adv_text_length", "text_length")},
	{advInfoCell("cmd.panel_adv_report_violation", "report_violation"), advToggleCell("dup_msg")},
	{advToggleCell("anti_spam"), advToggleCell("nsfw")},
	{advToggleCell("skip_verified")},
}

// onOffLabel renders a plain boolean as this locale's on/off word — the
// same two locale keys renderPanelRoute's toggle toast already uses, so a
// status line and a toggle's own toast never disagree on wording.
func onOffLabel(lang locale.Lang, on bool) string {
	if on {
		return locale.TPlain(lang, "cmd.panel_toggle_state_on")
	}
	return locale.TPlain(lang, "cmd.panel_toggle_state_off")
}

// advStatusLine formats one "├ label : value" row — the shared shape of
// every line in the live status header, string-valued (see
// panellists.go's listsStat/cmd.panel_lists_stat_line for the int-valued
// sibling used by «لیست‌ها»).
func advStatusLine(lang locale.Lang, labelKey, value string) string {
	return fmt.Sprintf(locale.TPlain(lang, "cmd.panel_adv_status_line"), locale.TPlain(lang, labelKey), value)
}

// activeLockNames lists every currently-enabled lock's display label,
// across all five lock tables — lockToggles, forwardLockToggles,
// mediaLockToggles, textLockToggles, serviceLockToggles (the forward/media
// tables were missing here until a structural-audit fix; see
// TestAdvancedStatusHeaderReflectsRealSettings) — honoring the same
// feature-kill-switch visibility every toggle page already respects — the
// 2026-08-29 "show only the locks that are actually on" requirement,
// extended past the spec's own three-line example to the group's REAL,
// complete configuration.
func (h *Handler) activeLockNames(ctx context.Context, lang locale.Lang, groupID int64, settings groupsettings.Settings) []string {
	var names []string
	for _, table := range [][]panelToggle{lockToggles, forwardLockToggles, mediaLockToggles, textLockToggles, serviceLockToggles} {
		for _, t := range h.visibleToggles(ctx, table) {
			if t.Get(settings) {
				names = append(names, t.Label(lang))
			}
		}
	}
	return names
}

// activeLocksSummary formats activeLockNames() as the one string both
// تنظیمات پیشرفته's status header and قفل‌ها home's own status line show —
// the joined display names, or the shared "none" wording when nothing is
// on. Extracted 2026-09-03 so the two headers can never quietly drift apart
// on what "active" means.
func (h *Handler) activeLocksSummary(ctx context.Context, lang locale.Lang, groupID int64, settings groupsettings.Settings) string {
	locks := h.activeLockNames(ctx, lang, groupID, settings)
	if len(locks) == 0 {
		return locale.TPlain(lang, "cmd.panel_adv_status_active_locks_empty")
	}
	return strings.Join(locks, "، ")
}

// renderAdvancedStatusHeader builds the live summary — 2026-08-29's fold-in
// of the separate "نمایش تمام تنظیمات گروه" request: every line here is
// computed from this group's actual current settings/data at render time,
// not a static template.
func (h *Handler) renderAdvancedStatusHeader(ctx context.Context, lang locale.Lang, groupID int64, settings groupsettings.Settings) string {
	var warnedCount int64
	if h.pg != nil {
		if n, err := h.pg.CountWarnedUsers(ctx, groupID); err == nil {
			warnedCount = n
		}
	}

	locksText := h.activeLocksSummary(ctx, lang, groupID, settings)

	lines := []string{
		locale.T(lang, "cmd.panel_title_advanced"),
		"",
		advStatusLine(lang, "cmd.panel_toggle_welcome", onOffLabel(lang, settings.WelcomeEnabled)),
		advStatusLine(lang, "cmd.panel_toggle_tabchi", onOffLabel(lang, settings.BlockTabchi)),
		// AntiSpamEnabled gates the whole Rule Engine (message-analyzer),
		// FloodRule included, and there is no standalone flood on/off
		// field — see this file's own doc comment for why this line reads
		// that master switch rather than a dedicated one.
		advStatusLine(lang, "cmd.panel_adv_status_flood", onOffLabel(lang, settings.AntiSpamEnabled)),
		locale.TPlain(lang, "cmd.panel_adv_status_separator"),
		advStatusLine(lang, "cmd.panel_adv_status_active_locks", locksText),
		advStatusLine(lang, "cmd.panel_adv_status_warned_users", fmt.Sprintf("%d", warnedCount)),
	}
	return strings.Join(lines, "\n")
}

// renderAdvancedHome is تنظیمات پیشرفته's whole screen: the live status
// header plus the spec grid, skipping any toggle cell whose underlying
// capability is switched off fleet-wide (features.Store) and any cell
// belonging to a row whose partner was already dropped — the grid never
// renders an empty row.
func (h *Handler) renderAdvancedHome(ctx context.Context, lang locale.Lang, groupID int64, settings groupsettings.Settings) (text, markup string) {
	visible := map[string]bool{}
	for _, t := range h.visibleToggles(ctx, advToggles) {
		visible[t.Key] = true
	}

	rows := make([][]inlineButton, 0, len(advGridRows)+1)
	for _, cellRow := range advGridRows {
		row := make([]inlineButton, 0, len(cellRow))
		for _, cell := range cellRow {
			switch cell.Kind {
			case advCellToggle:
				if !visible[cell.ToggleKey] {
					continue
				}
				toggle, _, _ := findToggle(cell.ToggleKey)
				if toggle == nil {
					continue
				}
				on := toggle.Get(settings)
				row = append(row, inlineButton{
					Text:              toggle.Label(lang),
					CallbackData:      panelTogglePrefix + cell.ToggleKey,
					Style:             toggleButtonStyle(on),
					IconCustomEmojiID: toggleIconCustomEmojiID(on),
				})
			case advCellRoute:
				row = append(row, inlineButton{Text: locale.TPlain(lang, cell.LabelKey), CallbackData: cell.Route})
			case advCellInfo:
				row = append(row, inlineButton{Text: locale.TPlain(lang, cell.LabelKey), CallbackData: panelAdvInfoPrefix + cell.Key})
			case advCellNotice:
				row = append(row, inlineButton{Text: locale.TPlain(lang, cell.LabelKey), CallbackData: panelAdvNoticePrefix + cell.Key})
			}
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	rows = append(rows, []inlineButton{{
		Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteHome,
		Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back"),
	}})

	return h.renderAdvancedStatusHeader(ctx, lang, groupID, settings), marshalKeyboard(rows)
}

// advInfoBack is the one Back row every read-only info screen shares,
// returning to تنظیمات پیشرفته rather than the home menu.
func advInfoBack(lang locale.Lang) []inlineButton {
	return []inlineButton{{
		Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteAdv,
		Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back"),
	}}
}

func advInfoPage(lang locale.Lang, body string) (text, markup string) {
	return body, marshalKeyboard([][]inlineButton{advInfoBack(lang)})
}

// permFlagLines lists Telegram's own captured group permissions
// (Settings.ChatStatus.Permissions — action-worker's chat-status sweep,
// see ChatPermissionsSnapshot's own doc comment) as real "restricted for
// members" facts — nil (no sweep yet) reports honestly that nothing has
// been captured rather than guessing.
func permFlagLines(lang locale.Lang, snap *groupsettings.ChatPermissionsSnapshot) string {
	if snap == nil {
		return locale.TPlain(lang, "cmd.panel_adv_info_group_permissions_unset")
	}
	type flag struct {
		on       bool
		labelKey string
	}
	flags := []flag{
		{snap.CanSendMessages, "cmd.panel_adv_perm_send_messages"},
		{snap.CanSendAudios, "cmd.panel_adv_perm_send_audios"},
		{snap.CanSendDocuments, "cmd.panel_adv_perm_send_documents"},
		{snap.CanSendPhotos, "cmd.panel_adv_perm_send_photos"},
		{snap.CanSendVideos, "cmd.panel_adv_perm_send_videos"},
		{snap.CanSendVideoNotes, "cmd.panel_adv_perm_send_video_notes"},
		{snap.CanSendVoiceNotes, "cmd.panel_adv_perm_send_voice_notes"},
		{snap.CanSendPolls, "cmd.panel_adv_perm_send_polls"},
		{snap.CanSendOtherMessages, "cmd.panel_adv_perm_send_other"},
		{snap.CanAddWebPagePreviews, "cmd.panel_adv_perm_web_preview"},
		{snap.CanChangeInfo, "cmd.panel_adv_perm_change_info"},
		{snap.CanInviteUsers, "cmd.panel_adv_perm_invite_users"},
		{snap.CanPinMessages, "cmd.panel_adv_perm_pin_messages"},
		{snap.CanManageTopics, "cmd.panel_adv_perm_manage_topics"},
		{snap.CanReactToMessages, "cmd.panel_adv_perm_react_messages"},
	}
	var restricted []string
	for _, f := range flags {
		if !f.on {
			restricted = append(restricted, locale.TPlain(lang, f.labelKey))
		}
	}
	if len(restricted) == 0 {
		return locale.TPlain(lang, "cmd.panel_adv_perm_none_restricted")
	}
	return fmt.Sprintf(locale.TPlain(lang, "cmd.panel_adv_perm_restricted_list"), strings.Join(restricted, "، "))
}

// renderAdvInfoRoute dispatches one "pnl:adv:info:<key>" read-only screen.
// ok is false for an unrecognized key, so the caller can fall through as
// an unhandled route exactly like every other renderPanelRoute branch.
func (h *Handler) renderAdvInfoRoute(ctx context.Context, lang locale.Lang, groupID int64, key string, settings groupsettings.Settings) (text, markup string, ok bool) {
	switch key {
	case "forced_join":
		t, m := h.renderForcedJoinEditScreen(lang, settings)
		return t, m, true

	case "warn_settings":
		t, m := h.renderWarnSettingsEditScreen(lang, settings)
		return t, m, true

	case "tabchi":
		// Read-only by design: BlockTabchi is a per-group field, but
		// whether to enforce it is a bot-owner decision (ownerToggles'
		// own doc comment — "گروه تله تبچی برای پنل ادمین اصلی هست"), so
		// a group admin may see the state but not flip it from here.
		body := locale.T(lang, "cmd.panel_adv_info_tabchi", onOffLabel(lang, settings.BlockTabchi))
		t, m := advInfoPage(lang, body)
		return t, m, true

	case "night_mode":
		t, m := h.renderNightModeEditScreen(lang, settings)
		return t, m, true

	case "flood":
		t, m := h.renderFloodEditScreen(ctx, lang, groupID, settings)
		return t, m, true

	case "text_length":
		t, m := h.renderTextLengthEditScreen(lang, settings)
		return t, m, true

	case "group_permissions":
		// Populates itself on demand (live getChat, Redis-cached) rather
		// than depending on action-worker's chat_status_sweep — see
		// refreshGroupPermissionsSnapshot's own doc comment.
		t, m := h.renderGroupPermissionsEditScreen(lang, h.refreshGroupPermissionsSnapshot(ctx, groupID, settings))
		return t, m, true

	case "group_cleanup":
		// Editable since 2026-09-03 (paneladvgroupcleanup.go): up to
		// maxGroupCleanupSlots daily times, each deleting every message
		// sent since the previous cleanup run. «پاکسازی» (config/locale/
		// commands.yaml's purge trigger, moderation_extra.go) is unrelated
		// and unchanged — a live, reply-scoped bulk delete, not a schedule.
		t, m := h.renderGroupCleanupEditScreen(lang, settings)
		return t, m, true

	case "report_violation":
		// Editable since 2026-09-03 (paneladvreport.go): «گزارش» (config/
		// locale/commands.yaml's report trigger, report.go) was always real
		// and working, but had no settings of any kind — it always ran and
		// always tagged every admin. It now has a master switch and the two
		// notification modes DigiAnti's own screen offers. «گزارشات» (this
		// grid's OTHER report button) is unrelated: صف بازبینی's pending count.
		t, m := h.renderReportViolationEditScreen(lang, settings)
		return t, m, true

	default:
		return "", "", false
	}
}

// advNoticeToast answers a "pnl:adv:notice:<key>" press with a toast and no
// screen — for a real capability this tier is not allowed to change.
func (h *Handler) advNoticeToast(lang locale.Lang, key string) string {
	switch key {
	case "feature_lock":
		// shared/features is a fleet-wide, root-admin-only switchboard
		// (featurepanel.go's own doc comment) — there is no per-group
		// "feature lock" to expose here, and exposing the fleet-wide one
		// to a group admin would be a permission-tier violation, not a
		// restructuring.
		return locale.TPlain(lang, "cmd.panel_adv_notice_feature_lock")
	default:
		return ""
	}
}
