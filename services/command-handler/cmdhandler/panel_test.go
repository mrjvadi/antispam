package cmdhandler

import (
	"encoding/json"
	"fmt"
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
	text, markup := renderHome(locale.DefaultLang, 3, 2, false, nil)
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
	// صف بازبینی/پیشنهادها/طول عمر پیام‌ها moved off the home menu
	// 2026-08-29 into هوش مصنوعی and تنظیمات پیشرفته respectively (see
	// panelredesign_test.go's TestRenderAIHomeShowsRealCapabilitiesOnly and
	// paneladvanced.go's advGridRows) — no longer expected here.
	want := map[string]bool{
		panelRouteLocks: true, panelRouteAdv: true, panelRouteLists: true,
		panelRouteHelp: true, panelRouteAI: true, panelRouteClose: true,
	}
	for _, route := range routes {
		delete(want, route)
	}
	if len(want) != 0 {
		t.Errorf("home is missing routes: %v", want)
	}
}

func TestRenderToggleSectionReflectsStateAndBackRoute(t *testing.T) {
	// BlockInlineBots/"inline", not BlockPhoto/"photo" — photo (and every
	// other media-type lock) moved out of lockToggles into its own
	// sub-page (mediaLockToggles, 2026-08-29); inline is a lockToggles
	// entry that's still there today.
	settings := groupsettings.Settings{BlockInlineBots: true, AntiSpamEnabled: false}
	_, markup := renderToggleSection(locale.DefaultLang, settings, "cmd.panel_menu_locks", lockToggles)
	keyboard := decodePanelMarkup(t, markup)

	seenInline := false
	seenBack := false
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			if button.CallbackData == panelTogglePrefix+"inline" {
				seenInline = true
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
	if !seenInline || !seenBack {
		t.Fatalf("toggle section missing inline or back button: %+v", keyboard)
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
	settings := groupsettings.Settings{BlockInlineBots: true}
	_, markup := renderToggleSectionPage(locale.DefaultLang, settings, "cmd.panel_menu_locks", lockToggles, "locks", 0, "")
	keyboard := decodePanelMarkup(t, markup)

	seenOn, seenOff := false, false
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			switch button.CallbackData {
			case panelTogglePrefix + "inline": // enabled and guaranteed on page 1
				seenOn = true
				if button.Style != "success" {
					t.Errorf("inline (on) style = %q, want \"success\"", button.Style)
				}
			// botjoin (BlockUnknownBots), not fwd — فوروارد moved out of
			// lockToggles into its own sub-page (forwardLockToggles,
			// 2026-08-29); botjoin is a lockToggles entry that's still
			// off by default (settings above never touches it).
			case panelTogglePrefix + "botjoin":
				seenOff = true
				if button.Style != "" {
					t.Errorf("botjoin (off) style = %q, want \"\" (no style)", button.Style)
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
	// fallback (config/locale/emoji.yaml), not a separate env var —
	// exercise the real override path rather than reaching into locale's
	// internals.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "emoji.yaml"),
		[]byte(`{"toggle_on":{"fallback":"🟢","premium_id":"5983064643633943612"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	locale.Configure(t.Context(), dir, time.Hour, nil)
	t.Cleanup(func() {
		// Configure(dir) only *reloads*, it never un-registers on its own —
		// overwrite the same file back to empty and reload once more so
		// this test doesn't leak the premium id into later tests.
		if err := os.WriteFile(filepath.Join(dir, "emoji.yaml"), []byte(`{}`), 0o644); err != nil {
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

// syntheticToggles builds n panelToggle entries with distinct keys and a
// no-op Get/Set — used where a test needs a list GUARANTEED to be longer
// than one page (panelTogglePageSize), rather than depending on a real
// production list's current length staying above that threshold. Found
// live 2026-09-06: lockToggles itself used to be long enough for this,
// but shrank to 15 entries once فوروارد/media locks moved out to their
// own sub-pages (2026-08-29) — and every OTHER real toggle list today
// (mediaLockToggles 15, textLockToggles 22, advToggles 8, ...) is also
// under panelTogglePageSize (24), so no single real list can be trusted
// to still exercise pagination as the panel keeps evolving.
func syntheticToggles(n int) []panelToggle {
	out := make([]panelToggle, n)
	for i := range out {
		out[i] = panelToggle{
			Key:      fmt.Sprintf("synthetic%d", i),
			LabelKey: fmt.Sprintf("cmd.panel_toggle_synthetic%d", i),
			Get:      func(groupsettings.Settings) bool { return false },
			Set:      func(*groupsettings.Settings, bool) {},
		}
	}
	return out
}

func TestRenderToggleSectionPageExposesNavigation(t *testing.T) {
	toggles := syntheticToggles(panelTogglePageSize + 1)
	_, markup := renderToggleSectionPage(locale.DefaultLang, groupsettings.Settings{}, "cmd.panel_menu_locks", toggles, "locks", 0, "")
	keyboard := decodePanelMarkup(t, markup)
	seenNext := false
	seenBack := false
	togglesOnPage := 0
	// Ask for the next page's route rather than hardcoding a constant:
	// pagination is generated now, so a test that pins the literal string
	// would break every time the scheme changes without telling us
	// anything about whether navigation actually works.
	nextRoute := panelPageRoute("locks", 1)
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			switch button.CallbackData {
			case nextRoute:
				seenNext = true
			case panelRouteHome:
				seenBack = true
			}
			if strings.HasPrefix(button.CallbackData, panelTogglePrefix) {
				togglesOnPage++
			}
		}
	}
	if !seenNext || !seenBack {
		t.Fatalf("first lock page missing navigation: %+v", keyboard)
	}
	if togglesOnPage != panelTogglePageSize {
		t.Fatalf("first lock page has %d toggles, want %d", togglesOnPage, panelTogglePageSize)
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
		t.Skipf("this case needs a middle page; lockToggles spans %d page(s) at the current page size", pageCount)
	}

	lastRow := func(t *testing.T, page int) []inlineButton {
		t.Helper()
		_, markup := renderToggleSectionPage(locale.DefaultLang, groupsettings.Settings{}, "cmd.panel_menu_locks", lockToggles, "locks", page, "")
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

// TestPanelTogglePageKeepsToggleOnItsPage checks the mapping rather than a
// hardcoded page number: which page a toggle lands on is a function of the
// page size, so pinning "video_note is on page 2" only pins the page size
// twice, and breaks every time it changes without saying anything about
// whether the mapping is right.
func TestPanelTogglePageKeepsToggleOnItsPage(t *testing.T) {
	for _, section := range [][]panelToggle{lockToggles, advToggles} {
		for i, tg := range section {
			want := i / panelTogglePageSize
			if got := panelTogglePage(tg.Key); got != want {
				t.Errorf("%q is at index %d, so it belongs on page %d, but panelTogglePage says %d",
					tg.Key, i, want, got)
			}
		}
	}
}

func TestLockHelpIndexExposesEveryLockWithoutToggleCallbacks(t *testing.T) {
	seen := make(map[string]bool, len(lockToggles))
	pageCount := (len(lockToggles) + panelTogglePageSize - 1) / panelTogglePageSize
	for page := 0; page < pageCount; page++ {
		text, markup := renderLockHelpIndex(locale.DefaultLang, page)
		if text == "" {
			t.Fatalf("help page %d has empty text", page)
		}
		keyboard := decodePanelMarkup(t, markup)
		for _, row := range keyboard.InlineKeyboard {
			for _, button := range row {
				if len(button.CallbackData) > 64 {
					t.Errorf("callback_data exceeds Telegram's 64-byte limit: %q", button.CallbackData)
				}
				if strings.HasPrefix(button.CallbackData, panelTogglePrefix) {
					t.Errorf("help button must not mutate a lock: %q", button.CallbackData)
				}
				if strings.HasPrefix(button.CallbackData, panelHelpLockPrefix) {
					seen[strings.TrimPrefix(button.CallbackData, panelHelpLockPrefix)] = true
				}
			}
		}
	}
	for _, toggle := range lockToggles {
		if !seen[toggle.Key] {
			t.Errorf("lock %q is missing from help index", toggle.Key)
		}
	}
}

func TestEveryLockHasDetailedLocalizedHelp(t *testing.T) {
	for _, lang := range []locale.Lang{locale.DefaultLang, locale.Lang("en")} {
		for _, toggle := range lockToggles {
			text, markup, ok := renderLockHelpDetail(lang, toggle.Key)
			if !ok || text == "" || markup == "" {
				t.Errorf("lang=%s lock=%s has incomplete detail result", lang, toggle.Key)
			}
			if strings.Contains(text, "cmd.help_lock_") {
				t.Errorf("lang=%s lock=%s is missing a localized description: %q", lang, toggle.Key, text)
			}
		}
	}
}

func TestEveryPanelHelpCategoryHasButtonsAndLocalizedDetails(t *testing.T) {
	introKeys := map[string]string{
		"adv": "cmd.help_adv_text", "mod": "cmd.help_mod_text", "notes": "cmd.help_notes_text",
		"exempt": "cmd.help_exempt_text", "joingate": "cmd.help_joingate_text",
		"setup": "cmd.help_setup_text", "fun": "cmd.help_fun_text",
	}
	for _, lang := range []locale.Lang{locale.DefaultLang, locale.Lang("en")} {
		for category, topics := range panelHelpTopics {
			_, markup := renderHelpTopicIndex(lang, category, introKeys[category])
			keyboard := decodePanelMarkup(t, markup)
			seen := map[string]bool{}
			for _, row := range keyboard.InlineKeyboard {
				for _, button := range row {
					if len(button.CallbackData) > 64 {
						t.Errorf("category=%s callback_data exceeds 64 bytes: %q", category, button.CallbackData)
					}
					if strings.HasPrefix(button.CallbackData, panelHelpTopicPrefix) {
						seen[strings.TrimPrefix(button.CallbackData, panelHelpTopicPrefix+category+":")] = true
					}
				}
			}
			for _, topic := range topics {
				if !seen[topic.Key] {
					t.Errorf("lang=%s category=%s topic=%s missing from keyboard", lang, category, topic.Key)
				}
				text, detailMarkup, ok := renderHelpTopicDetail(lang, category+":"+topic.Key)
				if !ok || text == "" || detailMarkup == "" || strings.Contains(text, "cmd.help_topic_") {
					t.Errorf("lang=%s category=%s topic=%s has incomplete detail", lang, category, topic.Key)
				}
			}
		}
	}
}

func TestToggleRequiresDeletePermissionClassification(t *testing.T) {
	for _, key := range []string{"link", "photo", "video", "gif", "sticker", "fwd", "pubcmd"} {
		if !toggleRequiresDelete(key) {
			t.Errorf("%s must require delete permission", key)
		}
	}
	for _, key := range []string{"botjoin", "botadder", "welcome", "captcha", "skip_verified", "forced_add", "goodbye"} {
		if toggleRequiresDelete(key) {
			t.Errorf("%s must not be classified as a delete-dependent toggle", key)
		}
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
