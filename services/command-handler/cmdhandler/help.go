package cmdhandler

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// help.go implements the standalone /help command (plan 082). /panel's own
// راهنما drill-down tree already exists (plan 072/3J, renderHelpHome/
// renderHelpTopicIndex in panel.go) but is only reachable by opening /panel
// itself, which requires CanManageSettings — an admin below that tier, and
// every regular member, had no way to ever see it. /help reuses the exact
// same body/menu locale keys (single source of truth for the text) but is
// its own command + its own "hlp:"-prefixed callback route, gated at CanBan
// (the same PermBan tier as the other read-only lookups: Info/Id/
// ChatStatus/GroupIntel) instead of reusing panel.go's stricter
// CanManageSettings gate — deliberately not a shared render function with
// renderHelpHome/renderHelpTopicIndex, since the two surfaces navigate back to
// different places (/panel's own home vs nowhere) and are gated at
// different permission tiers; keeping them separate avoids a single
// function serving two different permission contracts.

const (
	helpRouteHome     = "hlp:home"
	helpRouteLocks    = "hlp:locks"
	helpRouteAdvanced = "hlp:adv"
	helpRouteMod      = "hlp:mod"
	helpRouteNotes    = "hlp:notes"
	helpRouteExempt   = "hlp:exempt"
	helpRouteJoinGate = "hlp:joingate"
	helpRouteSetup    = "hlp:setup"
	helpRouteFun      = "hlp:fun"
)

func renderHelpCommandHome(lang locale.Lang) (text, replyMarkup string) {
	rows := [][]inlineButton{
		{
			{Text: locale.TPlain(lang, "cmd.help_menu_locks"), CallbackData: helpRouteLocks},
			{Text: locale.TPlain(lang, "cmd.help_menu_adv"), CallbackData: helpRouteAdvanced},
		},
		{
			{Text: locale.TPlain(lang, "cmd.help_menu_mod"), CallbackData: helpRouteMod},
			{Text: locale.TPlain(lang, "cmd.help_menu_notes"), CallbackData: helpRouteNotes},
		},
		{
			{Text: locale.TPlain(lang, "cmd.help_menu_exempt"), CallbackData: helpRouteExempt},
			{Text: locale.TPlain(lang, "cmd.help_menu_joingate"), CallbackData: helpRouteJoinGate},
		},
		{
			{Text: locale.TPlain(lang, "cmd.help_menu_setup"), CallbackData: helpRouteSetup},
			{Text: locale.TPlain(lang, "cmd.help_menu_fun"), CallbackData: helpRouteFun},
		},
	}
	return locale.T(lang, "cmd.help_header"), marshalKeyboard(rows)
}

func renderHelpCommandPage(lang locale.Lang, bodyKey string) (text, replyMarkup string) {
	rows := [][]inlineButton{{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: helpRouteHome, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}}}
	return locale.T(lang, bodyKey), marshalKeyboard(rows)
}

func (h *Handler) handleHelpCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	text, markup := renderHelpCommandHome(lang)
	send := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text, ReplyMarkup: markup}
	h.publishBestEffort(ctx, send.ActionSubject(), send)
	h.cleanupCommandMessage(ctx, event)
}

// handleHelpCallback re-checks CanBan on every press — a stale /help
// message could still be sitting in the group after the presser lost admin
// rights, mirroring handlePanelCallback's own re-check-every-click
// reasoning (anyone can physically press an inline button, not just
// whoever ran the command).
func (h *Handler) handleHelpCallback(ctx context.Context, event models.PanelCallbackEvent) {
	lang := h.langFor(ctx, event.ChatID)

	allowed, err := h.settings.CanBan(ctx, event.ChatID, event.UserID)
	if err != nil || !allowed {
		h.answerPanelCallback(ctx, event, locale.TPlain(lang, "cmd.panel_no_permission"))
		return
	}

	var text, markup string
	switch {
	case event.Data == helpRouteHome:
		text, markup = renderHelpCommandHome(lang)
	case event.Data == helpRouteLocks:
		text, markup = renderHelpCommandPage(lang, "cmd.help_locks_text")
	case event.Data == helpRouteAdvanced:
		text, markup = renderHelpCommandPage(lang, "cmd.help_adv_text")
	case event.Data == helpRouteMod:
		text, markup = renderHelpCommandPage(lang, "cmd.help_mod_text")
	case event.Data == helpRouteNotes:
		text, markup = renderHelpCommandPage(lang, "cmd.help_notes_text")
	case event.Data == helpRouteExempt:
		text, markup = renderHelpCommandPage(lang, "cmd.help_exempt_text")
	case event.Data == helpRouteJoinGate:
		text, markup = renderHelpCommandPage(lang, "cmd.help_joingate_text")
	case event.Data == helpRouteSetup:
		text, markup = renderHelpCommandPage(lang, "cmd.help_setup_text")
	case event.Data == helpRouteFun:
		text, markup = renderHelpCommandPage(lang, "cmd.help_fun_text")
	default:
		h.log.Warn("help: unrecognized route", logger.String("data", event.Data))
		h.answerPanelCallback(ctx, event, "")
		return
	}

	h.publishPanelEdit(ctx, event, lang, text, markup)
	h.answerPanelCallback(ctx, event, "")
}

// helpCallbackPrefix must match dispatcher's own copy exactly (see
// services/dispatcher/dispatcher/callback.go's helpCallbackPrefix) — used
// by panel.go's handlePanelMsg dispatch switch to route "hlp:"-prefixed
// PanelCallbackEvents here instead of handlePanelCallback.
const helpCallbackPrefix = "hlp:"
