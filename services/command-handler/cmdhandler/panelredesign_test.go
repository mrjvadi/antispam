package cmdhandler

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// panelredesign_test.go covers the 2026-08-29 /panel restructuring: the
// home menu's row layout, «لیست‌ها»'s live-stats formatting and row
// pairing, «تنظیمات پیشرفته»'s grid/status header, and «هوش مصنوعی». Every
// test here works against a zero-value-ish *Handler (nil pg/mongo/features,
// only log set) — none of the code paths exercised touch a real store,
// mirroring this package's existing convention of not unit-testing the
// live-DB fan-out itself (see dashboard.go, which has no test file at all
// for the same reason) while still pinning the deterministic layout logic.

func testRedesignHandler() *Handler {
	return &Handler{log: logger.Nop()}
}

// TestRenderHomeSpecLayout pins the exact row pairing the 2026-08-29 spec
// gives: قفل‌ها|لیست‌ها, راهنما|تنظیمات پیشرفته, هوش مصنوعی alone.
func TestRenderHomeSpecLayout(t *testing.T) {
	_, markup := renderHome(locale.Fa, 0, 0, false, nil)
	kb := decodePanelMarkup(t, markup)
	if len(kb.InlineKeyboard) < 3 {
		t.Fatalf("expected at least 3 rows, got %d: %+v", len(kb.InlineKeyboard), kb.InlineKeyboard)
	}
	row0 := kb.InlineKeyboard[0]
	if len(row0) != 2 || row0[0].CallbackData != panelRouteLocks || row0[1].CallbackData != panelRouteLists {
		t.Errorf("row 0 = %+v, want [locks, lists]", row0)
	}
	row1 := kb.InlineKeyboard[1]
	if len(row1) != 2 || row1[0].CallbackData != panelRouteHelp || row1[1].CallbackData != panelRouteAdv {
		t.Errorf("row 1 = %+v, want [help, advanced]", row1)
	}
	row2 := kb.InlineKeyboard[2]
	if len(row2) != 1 || row2[0].CallbackData != panelRouteAI {
		t.Errorf("row 2 = %+v, want [ai] alone", row2)
	}
}

// TestRenderHomeNoLongerHasReviewRecommendationsOrLifetime pins the
// 2026-08-29 follow-up move: صف بازبینی/پیشنهادها now live only on هوش
// مصنوعی (paneai.go), طول عمر پیام‌ها only on تنظیمات پیشرفته
// (paneladvanced.go's advGridRows) — none of the three should still
// appear as their own row on the home menu.
func TestRenderHomeNoLongerHasReviewRecommendationsOrLifetime(t *testing.T) {
	_, markup := renderHome(locale.Fa, 5, 5, false, nil)
	for _, route := range []string{panelRouteReviewQueue, panelRouteRecommendations, panelRouteLifetime} {
		if strings.Contains(markup, route) {
			t.Errorf("home menu should no longer contain route %q", route)
		}
	}
}

// TestRenderHomeAIRouteHiddenWhenFeatureOff — the same "not rendered at
// all when switched off" contract every other gated home row already has
// (صف بازبینی/پیشنهادها).
func TestRenderHomeAIRouteHiddenWhenFeatureOff(t *testing.T) {
	_, markup := renderHome(locale.Fa, 0, 0, false, func(route string) bool { return route != panelRouteAI })
	if strings.Contains(markup, panelRouteAI) {
		t.Error("AI route should be absent from the markup when its feature is switched off")
	}
}

// TestListsMenuRowPairingMatchesSpec pins the exact A|B pairing (and the
// two entries that stand alone) the 2026-08-29 spec gives.
func TestListsMenuRowPairingMatchesSpec(t *testing.T) {
	rows := buildListsMenuRows(locale.Fa)
	want := [][]string{
		{panelRouteListOwners, panelRouteListAdmins},
		{panelRouteListVIPs, panelRouteListFilters},
		{panelRouteListMuted, panelRouteListBanned},
		{panelRouteListExempt, panelRouteListWarned},
		{panelRouteListNotes},
		{panelRouteListUserOK, panelRouteListFwdOK},
		{panelRouteListSchedule},
	}
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d: %+v", len(rows), len(want), rows)
	}
	for i, row := range rows {
		if len(row) != len(want[i]) {
			t.Fatalf("row %d has %d buttons, want %d", i, len(row), len(want[i]))
		}
		for j, btn := range row {
			if btn.CallbackData != want[i][j] {
				t.Errorf("row %d button %d = %q, want %q", i, j, btn.CallbackData, want[i][j])
			}
		}
	}
}

// TestFormatListsStatsShowsAllTenInOrder pins the stats header's exact
// order — owners, admins, vips, muted, banned, warned, exempt, filters,
// special channel, notes — and that every count/label makes it into the
// text.
func TestFormatListsStatsShowsAllTenInOrder(t *testing.T) {
	body := formatListsStats(locale.Fa, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10)
	lines := strings.Split(body, "\n")
	if len(lines) != 10 {
		t.Fatalf("got %d stat lines, want 10: %q", len(lines), body)
	}
	wantCounts := []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	labelOrder := []string{"cmd.panel_list_owners", "cmd.panel_list_admins", "cmd.panel_list_vips",
		"cmd.panel_list_muted", "cmd.panel_list_banned", "cmd.panel_list_warned", "cmd.panel_list_exempt",
		"cmd.panel_list_filters", "cmd.panel_lists_stat_special_channel", "cmd.panel_list_notes"}
	for i, line := range lines {
		label := locale.TPlain(locale.Fa, labelOrder[i])
		if !strings.Contains(line, label) {
			t.Errorf("line %d = %q, missing expected label %q", i, line, label)
		}
		want := strconv.FormatInt(wantCounts[i], 10)
		if !strings.Contains(line, want) {
			t.Errorf("line %d = %q, missing expected count %q", i, line, want)
		}
	}
}

// TestAdvancedHomeRendersRealToggles checks that every real, existing
// advToggles capability the spec grid names (احراز هویت/captcha, افزودن
// اجباری/forced_add, خوش‌آمدگویی/welcome, پیام خداحافظی/goodbye, پیام
// تکراری/dup_msg, plus the three preserved extras — ضد اسپم/anti_spam,
// تصاویر نامناسب/nsfw, معافیت کاربران تأییدشده/skip_verified) still has a
// live callback button, wired through the exact same panelTogglePrefix
// mutation path every other toggle in this package uses.
func TestAdvancedHomeRendersRealToggles(t *testing.T) {
	h := testRedesignHandler()
	text, markup := h.renderAdvancedHome(context.Background(), locale.Fa, 1, groupsettings.Settings{})
	if text == "" {
		t.Fatal("expected non-empty status header text")
	}
	kb := decodePanelMarkup(t, markup)
	var routes []string
	for _, row := range kb.InlineKeyboard {
		for _, btn := range row {
			routes = append(routes, btn.CallbackData)
		}
	}
	joined := strings.Join(routes, " ")
	for _, key := range []string{"captcha", "forced_add", "welcome", "goodbye", "dup_msg", "anti_spam", "nsfw", "skip_verified"} {
		want := panelTogglePrefix + key
		if !strings.Contains(joined, want) {
			t.Errorf("advanced grid missing real toggle button %q", want)
		}
	}
}

// TestAdvancedHomeOmitsUnbackedSpecLabels — «ضد خیانت»/«سختگیرانه»/«قفل
// لیمیت» have no real capability anywhere in this codebase (see
// paneladvanced.go's own doc comment); the grid must never render a button
// for them, since a button that does nothing is worse than no button.
func TestAdvancedHomeOmitsUnbackedSpecLabels(t *testing.T) {
	h := testRedesignHandler()
	_, markup := h.renderAdvancedHome(context.Background(), locale.Fa, 1, groupsettings.Settings{})
	for _, unbacked := range []string{"ضد خیانت", "سختگیرانه", "قفل لیمیت"} {
		if strings.Contains(markup, unbacked) {
			t.Errorf("advanced grid renders a button for %q, which has no real backing capability", unbacked)
		}
	}
}

// TestAdvancedHomeTabchiIsReadOnly — تنظیمات پیشرفته shows ضد تبچی's
// status (per the group's real BlockTabchi field) but must never expose a
// toggle for it: that permission belongs to the bot owner (/superpanel),
// not a group admin (ownerToggles' own doc comment). Regression guard for
// the permission-tier requirement: the info screen exists, but no
// panelTogglePrefix+"tabchi" button may appear anywhere in this section.
func TestAdvancedHomeTabchiIsReadOnly(t *testing.T) {
	h := testRedesignHandler()
	_, markup := h.renderAdvancedHome(context.Background(), locale.Fa, 1, groupsettings.Settings{BlockTabchi: true})
	if strings.Contains(markup, panelTogglePrefix+"tabchi") {
		t.Error("تنظیمات پیشرفته must not expose a tabchi TOGGLE to a group admin — it is a bot-owner-only setting")
	}
	if !strings.Contains(markup, panelAdvInfoPrefix+"tabchi") {
		t.Error("تنظیمات پیشرفته should still show a read-only tabchi info entry")
	}

	text, _, ok := h.renderAdvInfoRoute(context.Background(), locale.Fa, 1, "tabchi", groupsettings.Settings{BlockTabchi: true})
	if !ok {
		t.Fatal("tabchi info route not recognized")
	}
	if !strings.Contains(text, locale.TPlain(locale.Fa, "cmd.panel_toggle_state_on")) {
		t.Errorf("tabchi info screen should reflect the group's real BlockTabchi=true state: %q", text)
	}
}

// TestAdvancedStatusHeaderReflectsRealSettings pins the 2026-08-29 "show
// the group's actual current configuration" requirement: turning a lock on
// makes it appear in the header's active-locks line, and the three
// headline indicators track their real underlying fields.
func TestAdvancedStatusHeaderReflectsRealSettings(t *testing.T) {
	h := testRedesignHandler()
	settings := groupsettings.Settings{WelcomeEnabled: true, BlockTabchi: true, AntiSpamEnabled: true, BlockPhoto: true}
	header := h.renderAdvancedStatusHeader(context.Background(), locale.Fa, 1, settings)

	photoLabel, _, _ := findToggle("photo")
	if photoLabel == nil {
		t.Fatal("photo toggle not found")
	}
	if !strings.Contains(header, photoLabel.Label(locale.Fa)) {
		t.Errorf("status header should list the enabled photo lock by name: %q", header)
	}
	onWord := locale.TPlain(locale.Fa, "cmd.panel_toggle_state_on")
	if strings.Count(header, onWord) < 3 {
		t.Errorf("expected welcome/tabchi/flood(anti_spam) all reading %q, got: %q", onWord, header)
	}

	// A group with nothing on should say so honestly rather than showing
	// an empty list. profanity defaults to on (nil BlockProfanity reads as
	// enabled — see ProfanityEnabled's own doc comment), so it must be
	// explicitly disabled to reach a truly empty active-locks state.
	off := false
	offHeader := h.renderAdvancedStatusHeader(context.Background(), locale.Fa, 1, groupsettings.Settings{BlockProfanity: &off})
	if !strings.Contains(offHeader, locale.TPlain(locale.Fa, "cmd.panel_adv_status_active_locks_empty")) {
		t.Errorf("a group with no locks enabled should show the empty-locks placeholder: %q", offHeader)
	}
}

// TestAdvInfoRoutesCoverEveryGridInfoCell — every advCellInfo/advCellNotice
// key referenced by advGridRows must actually be handled by
// renderAdvInfoRoute/advNoticeToast, or a real button in the panel would
// silently do nothing when pressed.
func TestAdvInfoRoutesCoverEveryGridInfoCell(t *testing.T) {
	h := testRedesignHandler()
	for _, row := range advGridRows {
		for _, cell := range row {
			switch cell.Kind {
			case advCellInfo:
				_, _, ok := h.renderAdvInfoRoute(context.Background(), locale.Fa, 1, cell.Key, groupsettings.Settings{})
				if !ok {
					t.Errorf("advCellInfo key %q has no renderAdvInfoRoute case", cell.Key)
				}
			case advCellNotice:
				if toast := h.advNoticeToast(locale.Fa, cell.Key); toast == "" {
					t.Errorf("advCellNotice key %q produced an empty toast", cell.Key)
				}
			case advCellToggle:
				if toggle, _, _ := findToggle(cell.ToggleKey); toggle == nil {
					t.Errorf("advCellToggle key %q does not resolve to a real panelToggle", cell.ToggleKey)
				}
			}
		}
	}
}

// TestRenderAIHomeShowsRealCapabilitiesOnly checks هوش مصنوعی's screen: it
// must reflect the group's real NSFW/Tabchi state and link to پیشنهادها
// (learning-worker's real recommendation queue) rather than fabricating a
// capability with no backing.
func TestRenderAIHomeShowsRealCapabilitiesOnly(t *testing.T) {
	h := testRedesignHandler()
	text, markup := h.renderAIHome(context.Background(), locale.Fa, 1, groupsettings.Settings{NSFWEnabled: true, BlockTabchi: false})
	if !strings.Contains(text, locale.TPlain(locale.Fa, "cmd.panel_toggle_nsfw")) {
		t.Errorf("AI screen should show the real NSFW status line: %q", text)
	}
	if !strings.Contains(markup, panelRouteRecommendations) {
		t.Error("AI screen should link to the real پیشنهادها (recommendations) screen")
	}
	if !strings.Contains(markup, panelRouteReviewQueue) {
		t.Error("AI screen should link to صف بازبینی (review queue), moved here 2026-08-29")
	}
	// No fabricated toggle: pressing this screen must never mutate NSFW
	// directly (see paneai.go's own doc comment on why it isn't duplicated
	// here) — it should route to تنظیمات پیشرفته instead, where the real
	// toggle re-renders correctly.
	if strings.Contains(markup, panelTogglePrefix+"nsfw") {
		t.Error("AI screen must not render its own nsfw toggle button — it would re-render the wrong screen on press")
	}
	// The AI screen used to also carry a تنظیمات پیشرفته shortcut button,
	// removed 2026-08-29 at the user's own request as redundant with
	// تنظیمات پیشرفته's home-menu entry.
	if strings.Contains(markup, panelRouteAdv) {
		t.Error("AI screen should no longer link to تنظیمات پیشرفته (removed 2026-08-29)")
	}
}

// TestPanelPermissionGateCoversNewRoutes — every /panel button press,
// including the new AI/advanced-info/advanced-notice routes, must still go
// through the same PermConfig capability check every other route already
// requires. This is a static guard against a new route being wired
// somewhere that bypasses handlePanelCallback's single checkCapability
// call — it asserts the new routes are recognized by renderPanelRoute
// (reachable only via that gate), not that the gate itself still runs
// (covered by handler.go's existing tests).
func TestPanelPermissionGateCoversNewRoutes(t *testing.T) {
	h := testRedesignHandler()
	settings := groupsettings.Settings{}
	for _, route := range []string{panelRouteAI, panelRouteAdv, panelAdvInfoPrefix + "warn_settings", panelAdvNoticePrefix + "feature_lock"} {
		_, _, _, handled := h.renderPanelRoute(context.Background(), locale.Fa, 1, 1, route, settings)
		if !handled {
			t.Errorf("route %q not recognized by renderPanelRoute", route)
		}
	}
}

// TestReviewQueueAndRecommendationsBackRouteToAI pins a structural-audit fix:
// صف بازبینی (pnl:rq) and پیشنهادهای هوشمند (pnl:rec) are both reached only
// from هوش مصنوعی (pnl:ai, see paneai.go's renderAIHome), so their Back
// button must return there — not straight to the home menu, which is what
// both of them did before this fix.
func TestReviewQueueAndRecommendationsBackRouteToAI(t *testing.T) {
	h := testRedesignHandler()

	_, rqMarkup := h.renderReviewQueue(context.Background(), locale.Fa, 1)
	if !strings.Contains(rqMarkup, panelRouteAI) {
		t.Errorf("review queue back button should route to panelRouteAI: %q", rqMarkup)
	}
	if strings.Contains(rqMarkup, panelRouteHome) {
		t.Errorf("review queue back button should no longer route straight to panelRouteHome: %q", rqMarkup)
	}

	_, recMarkup := h.renderRecommendations(context.Background(), locale.Fa, 1)
	if !strings.Contains(recMarkup, panelRouteAI) {
		t.Errorf("recommendations back button should route to panelRouteAI: %q", recMarkup)
	}
	if strings.Contains(recMarkup, panelRouteHome) {
		t.Errorf("recommendations back button should no longer route straight to panelRouteHome: %q", recMarkup)
	}
}

// TestForwardLocksAreOrdinaryIndependentToggles pins the 2026-08-29
// redesign that replaced the standalone forward-lock-mode picker
// (forwardlockmode.go, now deleted) per direct user correction: "قفل
// فوروارد باید مثل policies باشه". "fwd_channel"/"fwd_user" must behave
// EXACTLY like any other lock in this table — findable, independently
// toggleable, and policy-driven — with no special-cased picker screen
// anywhere in the panel toggle-press path.
func TestForwardLocksAreOrdinaryIndependentToggles(t *testing.T) {
	for _, key := range []string{"fwd_channel", "fwd_user"} {
		toggle, _, _ := findToggle(key)
		if toggle == nil {
			t.Fatalf("toggle %q not found in any lock table", key)
		}
		if !lockSupportsMode(key) {
			t.Errorf("%q should support the delete/warn/mute/ban action picker like every other real content lock", key)
		}
	}

	h := testRedesignHandler()
	settings := groupsettings.Settings{}
	text, _, _, handled := h.renderPanelRoute(context.Background(), locale.Fa, 1, 1, panelTogglePrefix+"fwd_channel", settings)
	if !handled {
		t.Fatal("panel fwd_channel toggle route not recognized")
	}
	// h.settings is nil in this test handler, so if the ordinary toggle
	// path (h.settings.UpdateSettings) were somehow bypassed by a leftover
	// special case, this would already have panicked rather than returned
	// a rendered section.
	if text == "" {
		t.Fatal("expected the re-rendered locks section text, got empty")
	}
}
