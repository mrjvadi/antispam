package cmdhandler

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func decodePanelMarkup(t *testing.T, markup string) inlineKeyboard {
	t.Helper()
	var keyboard inlineKeyboard
	if err := json.Unmarshal([]byte(markup), &keyboard); err != nil {
		t.Fatalf("invalid panel markup: %v", err)
	}
	return keyboard
}

func TestRenderHomeHasStableRoutes(t *testing.T) {
	text, markup := renderHome(locale.DefaultLang, 3, 2, false)
	if text == "" {
		t.Fatal("expected localized panel home text")
	}

	keyboard := decodePanelMarkup(t, markup)
	var routes []string
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			routes = append(routes, button.CallbackData)
		}
	}
	want := map[string]bool{
		panelRouteLocks: true, panelRouteAdv: true, panelRouteLists: true,
		panelRouteHelp: true, panelRouteReviewQueue: true,
		panelRouteRecommendations: true, panelRouteLifetime: true, panelRouteClose: true,
	}
	for _, route := range routes {
		delete(want, route)
	}
	if len(want) != 0 {
		t.Errorf("home is missing routes: %v", want)
	}
}

func TestRenderToggleSectionReflectsStateAndBackRoute(t *testing.T) {
	settings := groupsettings.Settings{BlockPhoto: true, AntiSpamEnabled: false}
	_, markup := renderToggleSection(locale.DefaultLang, settings, "cmd.panel_menu_locks", lockToggles)
	keyboard := decodePanelMarkup(t, markup)

	seenPhoto := false
	seenBack := false
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			if button.CallbackData == panelTogglePrefix+"photo" {
				seenPhoto = true
				if button.Style != "success" {
					t.Errorf("enabled toggle should have Bot API 9.4 style \"success\", got %q", button.Style)
				}
			}
			if button.CallbackData == panelRouteHome {
				seenBack = true
				if want := navButtonStyle("back"); button.Style != want {
					t.Errorf("back button should have style %q, got %q", want, button.Style)
				}
			}
		}
	}
	if !seenPhoto || !seenBack {
		t.Fatalf("toggle section missing photo or back button: %+v", keyboard)
	}
}

// TestToggleButtonStyleMatchesState pins Bot API 9.4's real button-color
// field (added Feb 2026, https://core.telegram.org/bots/api-changelog):
// an enabled toggle must render "success" (green) — only the active state
// is colored; a disabled toggle gets no style at all (the client's own
// default look), and pure navigation controls (Back/Previous/Next/Close,
// see navButtonStyle) are styled "danger" separately from toggles
// entirely.
func TestToggleButtonStyleMatchesState(t *testing.T) {
	if got := toggleButtonStyle(true); got != "success" {
		t.Fatalf("toggleButtonStyle(true) = %q, want \"success\"", got)
	}
	if got := toggleButtonStyle(false); got != "" {
		t.Fatalf("toggleButtonStyle(false) = %q, want \"\" (no style)", got)
	}
}

func TestRenderToggleSectionPageSetsStylePerToggle(t *testing.T) {
	settings := groupsettings.Settings{BlockPhoto: true}
	_, markup := renderToggleSectionPage(locale.DefaultLang, settings, "cmd.panel_menu_locks", lockToggles, "locks", 0)
	keyboard := decodePanelMarkup(t, markup)

	seenOn, seenOff := false, false
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			switch button.CallbackData {
			case panelTogglePrefix + "photo": // enabled
				seenOn = true
				if button.Style != "success" {
					t.Errorf("photo (on) style = %q, want \"success\"", button.Style)
				}
			case panelTogglePrefix + "fwd": // disabled (default false)
				seenOff = true
				if button.Style != "" {
					t.Errorf("fwd (off) style = %q, want \"\" (no style)", button.Style)
				}
			}
		}
	}
	if !seenOn || !seenOff {
		t.Fatalf("expected to see both an on and an off toggle button: %+v", keyboard)
	}
}

// TestToggleIconCustomEmojiIDOnlyForActiveAndRegistered pins Bot API
// 9.4's icon_custom_emoji_id (a dedicated button field, not text markup —
// unlike Emoji()/{emoji:name}, which only work in message bodies): an
// active toggle gets the registered "toggle_on" premium id, an inactive
// one never does, and an unregistered name must produce "" (so the
// json:",omitempty" tag omits the field — Telegram is stricter about this
// one than a missing key, an entitlement mismatch rejects the whole send).
func TestToggleIconCustomEmojiIDOnlyForActiveAndRegistered(t *testing.T) {
	if got := toggleIconCustomEmojiID(true); got != "" {
		t.Fatalf("unregistered active toggle icon = %q, want \"\"", got)
	}
	if got := toggleIconCustomEmojiID(false); got != "" {
		t.Fatalf("inactive toggle icon = %q, want \"\"", got)
	}

	// PremiumID now lives in the same emoji registry as the plain
	// fallback (settings/emoji.json), not a separate env var — exercise
	// the real override path (LOCALE_LANG_DIR/emoji.json) rather than
	// reaching into locale's internals.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "emoji.json"),
		[]byte(`{"toggle_on":{"fallback":"🟢","premium_id":"5983064643633943612"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	locale.Configure(t.Context(), dir, time.Hour, nil)
	t.Cleanup(func() {
		// Configure(dir) only *reloads*, it never un-registers on its own —
		// overwrite the same file back to empty and reload once more so
		// this test doesn't leak the premium id into later tests.
		if err := os.WriteFile(filepath.Join(dir, "emoji.json"), []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}
		locale.Configure(t.Context(), dir, time.Hour, nil)
	})

	if got := toggleIconCustomEmojiID(true); got != "5983064643633943612" {
		t.Fatalf("active toggle icon = %q, want the registered id", got)
	}
	if got := toggleIconCustomEmojiID(false); got != "" {
		t.Fatalf("inactive toggle icon must stay empty even when registered, got %q", got)
	}
}

func TestFindToggleCoversEveryPanelToggle(t *testing.T) {
	for _, section := range [][]panelToggle{lockToggles, advToggles} {
		for i := range section {
			got, _, header := findToggle(section[i].Key)
			if got == nil || got.Key != section[i].Key {
				t.Errorf("toggle %q was not found", section[i].Key)
			}
			if header == "" {
				t.Errorf("toggle %q has no section header", section[i].Key)
			}
		}
	}
}

func TestRenderToggleSectionPageExposesNavigation(t *testing.T) {
	_, markup := renderToggleSectionPage(locale.DefaultLang, groupsettings.Settings{}, "cmd.panel_menu_locks", lockToggles, "locks", 0)
	keyboard := decodePanelMarkup(t, markup)
	seenNext := false
	seenBack := false
	seenOnlyNine := 0
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			switch button.CallbackData {
			case panelRouteLocksPage2:
				seenNext = true
			case panelRouteHome:
				seenBack = true
			}
			if strings.HasPrefix(button.CallbackData, panelTogglePrefix) {
				seenOnlyNine++
			}
		}
	}
	if !seenNext || !seenBack {
		t.Fatalf("first lock page missing navigation: %+v", keyboard)
	}
	if seenOnlyNine != panelTogglePageSize {
		t.Fatalf("first lock page has %d toggles, want %d", seenOnlyNine, panelTogglePageSize)
	}
}

// TestRenderToggleSectionPageMergesBackWithLoneNavButton pins the user's
// explicit layout request: when only one of Previous/Next exists (the
// first or last page), Back must share that button's row instead of
// sitting alone on a row of its own. A middle page — both Previous and
// Next present — keeps Back on its own row below, unchanged.
func TestRenderToggleSectionPageMergesBackWithLoneNavButton(t *testing.T) {
	pageCount := (len(lockToggles) + panelTogglePageSize - 1) / panelTogglePageSize
	if pageCount < 3 {
		t.Fatalf("test assumes lockToggles spans at least 3 pages, got %d", pageCount)
	}

	lastRow := func(t *testing.T, page int) []inlineButton {
		t.Helper()
		_, markup := renderToggleSectionPage(locale.DefaultLang, groupsettings.Settings{}, "cmd.panel_menu_locks", lockToggles, "locks", page)
		keyboard := decodePanelMarkup(t, markup)
		if len(keyboard.InlineKeyboard) == 0 {
			t.Fatal("expected at least one row")
		}
		return keyboard.InlineKeyboard[len(keyboard.InlineKeyboard)-1]
	}

	// First page: only Next exists — Back must be merged onto that row.
	row := lastRow(t, 0)
	if len(row) != 2 || row[0].CallbackData != panelRouteHome || row[1].CallbackData != panelPageRoute("locks", 1) {
		t.Fatalf("first page: Back should share the row with Next, got %+v", row)
	}

	// Last page: only Previous exists — Back must be merged onto that row.
	row = lastRow(t, pageCount-1)
	if len(row) != 2 || row[0].CallbackData != panelRouteHome || row[1].CallbackData != panelPageRoute("locks", pageCount-2) {
		t.Fatalf("last page: Back should share the row with Previous, got %+v", row)
	}

	// A middle page has both Previous and Next — Back keeps its own row.
	if pageCount >= 3 {
		row = lastRow(t, 1)
		if len(row) != 1 || row[0].CallbackData != panelRouteHome {
			t.Fatalf("middle page: Back should be alone on its own row, got %+v", row)
		}
	}
}

func TestPanelTogglePageKeepsToggleOnItsPage(t *testing.T) {
	if got := panelTogglePage("video_note"); got != 1 {
		t.Fatalf("video_note should be on lock page 2, got %d", got)
	}
	if got := panelTogglePage("forced_add"); got != 0 {
		t.Fatalf("forced_add should be on advanced page 1, got %d", got)
	}
}

func TestPanelEditActionIsPinnedToCallbackBot(t *testing.T) {
	event := models.PanelCallbackEvent{ChatID: -100, MessageID: 77, BotID: 991}
	req := panelEditAction(event, "panel", `{"inline_keyboard":[]}`)
	if req.Action != models.ActionEditMessage {
		t.Fatalf("action = %q, want edit_message", req.Action)
	}
	if req.BotID != event.BotID || req.GroupID != event.ChatID || req.MessageID != event.MessageID {
		t.Fatalf("panel edit lost callback identity: %+v", req)
	}
	if req.ReplyMarkup == "" {
		t.Fatal("panel edit must carry reply markup")
	}
}

func TestPanelCloseAndAnswerKeepCallbackBot(t *testing.T) {
	event := models.PanelCallbackEvent{ChatID: -100, MessageID: 77, BotID: 991, CallbackQueryID: "cq-1"}
	closeReq := panelCloseAction(event)
	if closeReq.Action != models.ActionDelete || closeReq.BotID != event.BotID {
		t.Fatalf("close action is not pinned to callback bot: %+v", closeReq)
	}
	answerReq := panelAnswerAction(event, "updated")
	if answerReq.Action != models.ActionAnswerCallback || answerReq.BotID != event.BotID || answerReq.CallbackQueryID != event.CallbackQueryID {
		t.Fatalf("answer action is not pinned to callback bot: %+v", answerReq)
	}
}

// TestPanelListsHeadersAreDistinct pins a real bug found by inspection:
// renderListsAdmins and renderListsExempt used to share cmd.panel_lists_header
// ("Group admins:"), so لیست‌ها's exempted-users sub-list rendered under the
// admin-list header. They must use distinct keys in every language.
func TestPanelListsHeadersAreDistinct(t *testing.T) {
	for _, lang := range []locale.Lang{locale.DefaultLang, locale.En} {
		admins := locale.T(lang, "cmd.panel_lists_header")
		exempt := locale.T(lang, "cmd.panel_lists_header_exempt")
		if admins == "" || admins == "cmd.panel_lists_header" {
			t.Errorf("missing cmd.panel_lists_header for %s", lang)
		}
		if exempt == "" || exempt == "cmd.panel_lists_header_exempt" {
			t.Errorf("missing cmd.panel_lists_header_exempt for %s", lang)
		}
		if admins == exempt {
			t.Errorf("%s: admin and exempt list headers must differ, both = %q", lang, admins)
		}
	}
}

func TestPanelLocalesHaveCoreLabels(t *testing.T) {
	for _, lang := range []locale.Lang{locale.DefaultLang, locale.En} {
		for _, key := range []string{"cmd.panel_header", "cmd.panel_menu_locks", "cmd.panel_no_permission", "cmd.panel_updated"} {
			if got := locale.T(lang, key); got == "" || got == key {
				t.Errorf("missing panel localization %s/%s: %q", lang, key, got)
			}
		}
	}
}
