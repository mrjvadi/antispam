// Package cmdhandler's panelpv.go: /panel opened from a private chat with
// the bot instead of inside a group — an admin managing one of their
// groups from DM. Layered entirely on top of panel.go's existing,
// group-agnostic render* functions (renderHome, renderPanelRoute,
// renderToggleSectionPage, ...) and renderPanelRoute specifically — the
// two surfaces share every render/business-logic path; PV only adds:
//
//  1. Resolving *which* group is being managed, since a private chat has
//     no implicit group context (see shared/groupsettings.GroupsForAdmin
//     and the "pnv:<group_id>:<route>" callback scheme below).
//  2. Resolving *which bot* to reply through, since — unlike a group,
//     where any candidate bot can send the initial message — only the one
//     bot a user is actually DMing can ever message them. Subsequent
//     button presses don't need this: dispatcher already reads it off the
//     panel message's own sender (cq.Message.From.ID), exactly like the
//     in-group flow.
package cmdhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// pvGroupPickerLimit bounds how many of an admin's groups the picker
// resolves live titles for — each one costs a getChat round trip, same
// "keep one panel page readable, keep Telegram calls bounded" reasoning as
// listedUsersLimit.
const pvGroupPickerLimit = 20

// pnvPickRoute re-renders the group picker — the one PV callback route
// with no in-group equivalent at all (every other "pnv:<group_id>:<route>"
// callback reuses the exact same route strings the in-group panel does,
// see parsePVCallback).
const pnvPickRoute = "pnv:pick"

// resolveBotIDFromLabel reads BOT_TOKEN_<LABEL> and extracts the numeric
// bot id from the token's own "<bot_id>:<secret>" shape — Telegram's
// documented token format. gateway/action-worker instead resolve this via
// a live getMe call at their own startup; parsing the token directly here
// gets the same answer without a network round trip on the hot path of
// every private /panel command, and is exactly as trustworthy since this
// project already trusts BOT_TOKEN_<LABEL> as configured correctly (the
// same assumption gateway/action-worker make of their own tokens).
func resolveBotIDFromLabel(label string) (int64, bool) {
	if label == "" {
		return 0, false
	}
	return resolveBotIDFromToken(sharedcfg.Env("BOT_TOKEN_"+strings.ToUpper(label), ""))
}

// resolveBotIDFromToken is resolveBotIDFromLabel's core, factored out so
// handlePanelSendToPV (which already has a token in hand — h.botToken,
// "any configured bot," the same one /info's own Telegram lookups use —
// and has no label to look one up by) can reuse the exact same parsing.
func resolveBotIDFromToken(token string) (int64, bool) {
	if token == "" {
		return 0, false
	}
	idStr, _, ok := strings.Cut(token, ":")
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// parsePVCallback splits a "pnv:<group_id>:<route>" callback_data into the
// group being managed and the equivalent "pnl:<route>" string —
// renderPanelRoute's own vocabulary, so it never needs to know PV panels
// exist. The exact inverse of rewriteMarkupForPV.
func parsePVCallback(data string) (groupID int64, route string, ok bool) {
	rest, ok := strings.CutPrefix(data, panelCallbackPrefixPV)
	if !ok {
		return 0, "", false
	}
	idStr, inner, ok := strings.Cut(rest, ":")
	if !ok {
		return 0, "", false
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return 0, "", false
	}
	return id, panelCallbackPrefix + inner, true
}

// rewriteMarkupForPV rewrites every "pnl:..." callback_data a render*
// function produced into "pnv:<group_id>:..." — the private-chat panel's
// own scheme, which must carry the group being managed since (unlike an
// in-group panel message) the chat itself never implies one. This is the
// only place PV-specific knowledge touches rendering output; every
// render* function itself stays completely unaware PV panels exist.
func rewriteMarkupForPV(markup string, groupID int64) string {
	var kb inlineKeyboard
	if err := json.Unmarshal([]byte(markup), &kb); err != nil {
		return markup
	}
	for i := range kb.InlineKeyboard {
		for j := range kb.InlineKeyboard[i] {
			btn := &kb.InlineKeyboard[i][j]
			if rest, ok := strings.CutPrefix(btn.CallbackData, panelCallbackPrefix); ok {
				btn.CallbackData = fmt.Sprintf("%s%d:%s", panelCallbackPrefixPV, groupID, rest)
			}
		}
	}
	return marshalKeyboard(kb.InlineKeyboard)
}

// addPVBackToListButton appends a "🔙 لیست گروه‌ها" row so a PV panel's
// home page can return to the group picker — the one navigation option
// that has no equivalent button in the in-group panel (there's only ever
// one group to go "back" to there).
func addPVBackToListButton(markup string, lang locale.Lang) string {
	var kb inlineKeyboard
	if err := json.Unmarshal([]byte(markup), &kb); err != nil {
		return markup
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, []inlineButton{
		{Text: locale.TPlain(lang, "cmd.panelpv_back_to_list"), CallbackData: pnvPickRoute},
	})
	return marshalKeyboard(kb.InlineKeyboard)
}

// addSuperAdminSettingsButton appends a row linking to this group's
// super-admin-only settings (cross_group/dry_run — see superToggles) onto
// an already-rendered PV home screen — only when the viewer is a super
// admin. 2026-08-25 fix ("تمام تنظیمات هر گروه باید وقتی روش زدم بیاد نه
// این که بغلش بنویس تنظیمات ویژه"): the group picker used to show two
// buttons per group (open full panel / open special settings); the user
// wanted one button that leads to everything, so the special-settings
// entry point moved from the picker row into the opened panel's own home
// screen instead of disappearing — a super admin still reaches
// cross_group/dry_run, just one tap further in rather than duplicated at
// the picker.
func addSuperAdminSettingsButton(markup string, lang locale.Lang, groupID int64) string {
	var kb inlineKeyboard
	if err := json.Unmarshal([]byte(markup), &kb); err != nil {
		return markup
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, []inlineButton{
		{Text: locale.TPlain(lang, "cmd.superpanel_group_settings_btn"), CallbackData: fmt.Sprintf("%s%d:home", superPanelCallbackPrefix, groupID)},
	})
	return marshalKeyboard(kb.InlineKeyboard)
}

// preferAdminLanguage implements the additive half of Plan 013 §8.1's
// UserUILocale/GroupOutputLocale split for this file's private/DM panel
// surfaces: languageCode (CommandEvent/PanelCallbackEvent.LanguageCode,
// carried raw since plan 044) is preferred when it normalizes to a known
// catalog; otherwise fallback — whatever this call site already used
// before this helper existed — is returned unchanged. This is
// deliberately not locale.ResolveUserUILocale: that function's own
// ultimate fallback is English (§8.1's literal wording for the admin/
// private UI chain), which would silently change this file's own
// established "no signal -> DefaultLang(fa)" behavior for the case where
// the admin's language_code is absent/unrecognized — a real regression
// this project's existing users would see with no opt-in. Preferring the
// admin's own known language for a private, per-admin surface (rather
// than the group's configured output language) is the actual fix;
// changing what happens when nothing is known is not part of it.
func preferAdminLanguage(languageCode string, fallback locale.Lang) locale.Lang {
	if lang, ok := locale.NormalizeBCP47(languageCode); ok {
		return lang
	}
	return fallback
}

// renderPVPicker builds the group-picker page: one button per group the
// admin manages, best-effort resolving a live title (falling back to the
// numeric id, same "never block navigation on a lookup failure"
// convention as لیست‌ها).
// The per-group title lookups run concurrently (superAdminGroupRows →
// groupLabels, parallel.go) rather than one after another: getChatTitle is
// an uncached live Bot API call, so an admin managing pvGroupPickerLimit
// groups used to cost up to 20 × the 10s http.Client timeout — 200s of one
// JetStream processing slot for a single /panel, nearly seven times
// CMD_ACK_WAIT. Rows keep their original order (labels come back indexed
// by input position), and each label is still exactly what
// resolveGroupLabel produced before, fallback included.
// The cap is announced rather than silent (2026-09-03 audit fix): an admin
// of more than pvGroupPickerLimit groups used to be shown the first 20 with
// nothing saying the rest existed, so the missing groups read as "the bot
// forgot them" — the same complaint that produced /superpanel's own group
// pagination ("وقتی که گروه‌ها رو میزنم بقیه‌ی گروه‌ها رو نمیاره"). Paginating
// this picker the way superPanelGroupsPageRoute does is the real fix and is
// left as its own change; being honest about the cut is not.
func (h *Handler) renderPVPicker(ctx context.Context, lang locale.Lang, groupIDs []int64) (text, markup string) {
	truncated := len(groupIDs) > pvGroupPickerLimit
	if truncated {
		groupIDs = groupIDs[:pvGroupPickerLimit]
	}
	rows := h.superAdminGroupRows(ctx, lang, groupIDs)
	header := locale.T(lang, "cmd.panelpv_pick_header")
	if truncated {
		header += "\n" + locale.T(lang, "cmd.panelpv_pick_truncated", pvGroupPickerLimit)
	}
	return header, marshalKeyboard(rows)
}

// panelPVRequestArgs are the "/panel <arg>" values (any language) that
// mean "deliver this to my private chat instead" — checked case-
// insensitively, whitespace-trimmed, against whatever parseCommand left
// as event.Args (Persian "پنل پی وی" splits on the first space into
// cmd="پنل", args="پی وی", same shape as any other command argument).
var panelPVRequestArgs = map[string]bool{
	"pv": true, "پیوی": true, "پی وی": true, "پی‌وی": true,
}

func isPanelPVRequest(args string) bool {
	return panelPVRequestArgs[strings.ToLower(strings.TrimSpace(args))]
}

// handlePanelSendToPV implements "/panel pv" (پنل پی‌وی) typed inside a
// group: renders that same group's panel — groupID is already known here,
// no picker/GroupsForAdmin lookup needed, unlike handlePanelCommandPV's
// cold-DM entry point — and delivers it as a private message to whoever
// ran the command, using the exact same "pnv:<group_id>:<route>" callback
// scheme (rewriteMarkupForPV) and renderPanelRoute every PV panel button
// press already goes through: once a panel is open in PV, every click
// behaves identically no matter which flow put it there.
//
// The delivery bot is resolved from h.botToken ("any configured bot," the
// same one /info's getChatMember/getChatAdministrators calls already
// trust) rather than a group-specific candidate — Telegram will simply
// reject the send if this particular bot has never been DMed by the
// admin before; that's an inherent platform constraint (a bot can't
// message a user who hasn't started a chat with it), not something this
// project can route around, so it's surfaced as a normal best-effort send
// rather than something this handler tries to predict.
func (h *Handler) handlePanelSendToPV(ctx context.Context, event models.CommandEvent) {
	groupID := event.ChatID

	botID, ok := resolveBotIDFromToken(h.botToken)
	if !ok {
		h.log.Warn("panel(pv-forward): could not resolve a bot id to deliver through")
		return
	}

	snap, err := h.settings.Get(ctx, groupID)
	if err != nil {
		h.log.Warn("panel(pv-forward): failed to read settings", logger.Error(err))
		return
	}
	lang := preferAdminLanguage(event.LanguageCode, locale.Lang(snap.Settings.Language))

	var pendingReview, recommendations int64
	if h.pg != nil {
		pendingReview, _ = h.countPendingReviewQueueCached(ctx, groupID)
		recommendations, _ = h.countRuleRecommendationsCached(ctx, groupID, recommendationMinSamples, recommendationMinDismissalRate)
	}
	// showSettingsUIPilot is always false in PV: rewriteMarkupForPV/
	// parsePVCallback only know how to carry group context through
	// "pnl:"-prefixed callback_data, not the pilot's own "set:" scheme
	// (see the doc comment on the panelRouteHome case in renderPanelRoute)
	// — showing the button here would render a button that can't actually
	// work from a private chat.
	text, markup := renderHome(lang, pendingReview, recommendations, false, h.routeFilter(ctx))
	markup = rewriteMarkupForPV(markup, groupID)

	send := models.ActionRequest{GroupID: event.UserID, Action: models.ActionSendMessage, Reason: text, ReplyMarkup: markup, BotID: botID, InteractivePanel: true}
	h.publishBestEffort(ctx, send.ActionSubject(), send)

	confirm := models.ActionRequest{
		GroupID: groupID,
		Action:  models.ActionSendMessage,
		Reason:  locale.T(lang, "cmd.panel_sent_to_pv"),
	}
	h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)

	cleanup := models.ActionRequest{
		GroupID:   groupID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}

// handlePanelCommandPV is /panel's entry point from a private chat —
// dispatcher only ever forwards it here after already having recognized
// the command and set BotLabel (see dispatcher.routePrivateAdminCommand),
// and command-handler's own generic admin-permission gate is bypassed for
// this one case in handle() (same precedent as /setup), since a private
// chat's ChatID is never a group and CanManageLocks(ctx, ChatID, ...)
// would always fail it — GroupsForAdmin is this flow's own authorization
// question instead: "is there any group at all this user may manage,"
// with the specific group re-verified again on every subsequent button
// press in handlePanelCallbackPV.
func (h *Handler) handlePanelCommandPV(ctx context.Context, event models.CommandEvent) {
	botID, ok := resolveBotIDFromLabel(event.BotLabel)
	if !ok {
		h.log.Warn("panel(pv): could not resolve bot id for label — dropping",
			logger.String("bot_label", event.BotLabel))
		return
	}

	groups, err := h.settings.GroupsForAdmin(ctx, event.UserID)
	if err != nil {
		h.log.Warn("panel(pv): admin group lookup failed", logger.Error(err))
		return
	}

	lang := locale.DefaultLang // no group context yet to read a language preference from

	var text, markup string
	switch len(groups) {
	case 0:
		text = locale.T(lang, "cmd.panelpv_no_groups")
	case 1:
		groupID := groups[0]
		snap, err := h.settings.Get(ctx, groupID)
		if err != nil {
			h.log.Warn("panel(pv): failed to read settings", logger.Error(err))
			return
		}
		groupLang := preferAdminLanguage(event.LanguageCode, locale.Lang(snap.Settings.Language))
		var pendingReview, recommendations int64
		if h.pg != nil {
			pendingReview, _ = h.countPendingReviewQueueCached(ctx, groupID)
			recommendations, _ = h.countRuleRecommendationsCached(ctx, groupID, recommendationMinSamples, recommendationMinDismissalRate)
		}
		text, markup = renderHome(groupLang, pendingReview, recommendations, false, h.routeFilter(ctx)) // see the other renderHome(..., false) call site's doc comment
		markup = rewriteMarkupForPV(markup, groupID)
	default:
		text, markup = h.renderPVPicker(ctx, lang, groups)
	}

	send := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text, ReplyMarkup: markup, BotID: botID, InteractivePanel: true}
	h.publishBestEffort(ctx, send.ActionSubject(), send)
}

// handlePanelCallbackPV mirrors handlePanelCallback but for a "pnv:"
// callback: re-derives the target group from callback_data (never trusted
// blindly — CanManageSettings is re-checked here exactly as it is for
// every in-group panel press), then delegates to the exact same
// renderPanelRoute every in-group button press uses, translating
// renderPanelRoute's plain "pnl:" output back into "pnv:<group_id>:" via
// rewriteMarkupForPV before publishing.
func (h *Handler) handlePanelCallbackPV(ctx context.Context, event models.PanelCallbackEvent) {
	if event.Data == pnvPickRoute {
		groups, err := h.settings.GroupsForAdmin(ctx, event.UserID)
		if err != nil {
			h.answerPanelCallback(ctx, event, "")
			return
		}
		text, markup := h.renderPVPicker(ctx, locale.DefaultLang, groups)
		h.publishPanelEdit(ctx, event, locale.DefaultLang, text, markup)
		h.answerPanelCallback(ctx, event, "")
		return
	}

	groupID, route, ok := parsePVCallback(event.Data)
	if !ok {
		h.answerPanelCallback(ctx, event, "")
		return
	}

	// Never trust groupID from callback_data alone: re-verify on every
	// single press, exactly like the in-group panel re-checks
	// event.ChatID. A stale button (the admin was since demoted, or this
	// callback_data was tampered with) must be rejected here. A super
	// admin (root or DB-granted) is authorized for every group this way
	// too — not just ones they happen to also be a real Telegram admin
	// of — since /finduser's picker (finduser.go) routes here for
	// exactly that support use case.
	allowed, err := h.settings.CanManageSettings(ctx, groupID, event.UserID)
	if err != nil {
		h.answerPanelCallback(ctx, event, "")
		return
	}
	viewerIsSuperAdmin := false
	if sa, saErr := h.isSuperAdmin(ctx, event.UserID); saErr == nil && sa {
		viewerIsSuperAdmin = true
		allowed = true
	}
	if !allowed {
		h.answerPanelCallback(ctx, event, locale.TPlain(locale.DefaultLang, "cmd.panel_no_permission"))
		return
	}

	snap, err := h.settings.Get(ctx, groupID)
	if err != nil {
		h.log.Warn("panel(pv): failed to read settings", logger.Error(err))
		h.answerPanelCallback(ctx, event, "")
		return
	}
	lang := preferAdminLanguage(event.LanguageCode, locale.Lang(snap.Settings.Language))

	if route == panelRouteClose {
		h.publishPanelClose(ctx, event)
		h.answerPanelCallback(ctx, event, "")
		return
	}

	text, markup, toast, handled := h.renderPanelRoute(ctx, lang, groupID, event.UserID, route, snap.Settings)
	if !handled {
		h.answerPanelCallback(ctx, event, "")
		return
	}
	if text == "" {
		h.answerPanelCallback(ctx, event, toast)
		return
	}

	markup = rewriteMarkupForPV(markup, groupID)
	if route == panelRouteHome {
		if viewerIsSuperAdmin {
			markup = addSuperAdminSettingsButton(markup, lang, groupID)
		}
		markup = addPVBackToListButton(markup, lang)
	}

	h.publishPanelEdit(ctx, event, lang, text, markup)
	h.answerPanelCallback(ctx, event, toast)
}
