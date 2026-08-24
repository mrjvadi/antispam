package cmdhandler

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
)

func TestRenderHelpCommandHomeHasAllCategoryRoutes(t *testing.T) {
	text, markup := renderHelpCommandHome(locale.DefaultLang)
	if text == "" {
		t.Fatal("expected localized help home text")
	}

	keyboard := decodePanelMarkup(t, markup)
	var routes []string
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			routes = append(routes, button.CallbackData)
		}
	}
	want := map[string]bool{
		helpRouteLocks: true, helpRouteAdvanced: true, helpRouteMod: true,
		helpRouteNotes: true, helpRouteExempt: true, helpRouteJoinGate: true,
		helpRouteSetup: true, helpRouteFun: true,
	}
	for _, route := range routes {
		delete(want, route)
	}
	if len(want) != 0 {
		t.Errorf("help home is missing routes: %v", want)
	}

	// Every route must carry the "hlp:" prefix (not "pnl:help:...") so
	// dispatcher's own copy of helpCallbackPrefix routes it here instead of
	// through the CanManageSettings-gated handlePanelCallback path.
	for _, route := range routes {
		if route[:4] != "hlp:" {
			t.Errorf("route %q does not use the hlp: prefix", route)
		}
	}
}

func TestRenderHelpCommandPageBacksToHelpHome(t *testing.T) {
	text, markup := renderHelpCommandPage(locale.DefaultLang, "cmd.help_locks_text")
	if text == "" {
		t.Fatal("expected localized help page body text")
	}

	keyboard := decodePanelMarkup(t, markup)
	sawBack := false
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			if button.CallbackData == helpRouteHome {
				sawBack = true
			}
			// Must never route back into /panel's own home — /help is a
			// standalone surface with no CanManageSettings-gated session
			// behind it.
			if button.CallbackData == panelRouteHome {
				t.Error("help page's back button must not route into /panel's home")
			}
		}
	}
	if !sawBack {
		t.Error("expected a back button routing to helpRouteHome")
	}
}
