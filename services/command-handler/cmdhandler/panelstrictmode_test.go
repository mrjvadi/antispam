package cmdhandler

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// panelstrictmode_test.go covers the 2026-09-03 relocation: every
// mode-capable lock's action picker moved off its own Locks/Forward/Media/
// Text page and into one combined «سخت‌گیرانه» screen — see
// panellockmode.go's renderStrictModeSection/handleStrictModeRoute and
// panel.go's now-unconditional empty expandedKey on a toggle press.

// TestStrictModeCombinesEveryModeCapableTableInOrder pins strictModeLocks'
// own contract: قفل‌ها, then فوروارد, مدیا, قفل متن, in that order, with
// سرویس تلگرام (no sender to punish) excluded entirely.
func TestStrictModeCombinesEveryModeCapableTableInOrder(t *testing.T) {
	h := testRedesignHandler()
	locks := h.strictModeLocks(context.Background())

	want := len(lockToggles) + len(forwardLockToggles) + len(mediaLockToggles) + len(textLockToggles)
	if len(locks) != want {
		t.Fatalf("strictModeLocks returned %d locks, want %d (lockToggles+forwardLockToggles+mediaLockToggles+textLockToggles)",
			len(locks), want)
	}
	if locks[0].Key != lockToggles[0].Key {
		t.Errorf("first entry = %q, want lockToggles' own first entry %q — the combined order must start with قفل‌ها", locks[0].Key, lockToggles[0].Key)
	}
	if locks[len(lockToggles)].Key != forwardLockToggles[0].Key {
		t.Errorf("entry right after lockToggles = %q, want forwardLockToggles' first entry %q", locks[len(lockToggles)].Key, forwardLockToggles[0].Key)
	}

	for _, svc := range serviceLockToggles {
		for _, l := range locks {
			if l.Key == svc.Key {
				t.Errorf("سرویس تلگرام lock %q has no sender to punish and must not appear in سخت‌گیرانه", svc.Key)
			}
		}
	}
}

// TestStrictModeRowShowsCurrentModeNotAToggle — this screen is about the
// ACTION a lock takes, not whether it's on. A row must show the lock's
// label plus its current mode as plain text, never the green/off toggle
// styling a plain on/off button carries.
func TestStrictModeRowShowsCurrentModeNotAToggle(t *testing.T) {
	h := testRedesignHandler()
	s := groupsettings.Settings{Policies: map[models.PolicyKey]models.PolicySpec{
		"content.link": {Enabled: true, Delete: true, Action: models.PolicyActionMute},
	}}
	page := toggleSectionPageOf(h.strictModeLocks(context.Background()), "link")
	text, markup := h.renderStrictModeSection(context.Background(), locale.Fa, 1, s, page, "")
	if text == "" || markup == "" {
		t.Fatal("سخت‌گیرانه rendered empty text/markup")
	}
	kb := decodePanelMarkup(t, markup)

	linkLabel, _, _ := findToggle("link")
	if linkLabel == nil {
		t.Fatal("link toggle not found")
	}
	modeLabel, _ := enumwords.DisplayWord("lock_mode", string(locale.Fa), "mute")
	wantText := locale.TPlain(locale.Fa, "cmd.panel_strict_row_label", linkLabel.Label(locale.Fa), modeLabel)

	var found *inlineButton
	for _, row := range kb.InlineKeyboard {
		for i := range row {
			if row[i].CallbackData == panelStrictOpenPrefix+"link" {
				found = &row[i]
			}
		}
	}
	if found == nil {
		t.Fatalf("no row for link (callback %q) in سخت‌گیرانه: %+v", panelStrictOpenPrefix+"link", kb.InlineKeyboard)
	}
	if found.Text != wantText {
		t.Errorf("link row text = %q, want %q", found.Text, wantText)
	}
	if found.Style != "" {
		t.Errorf("link row has toggle Style %q — سخت‌گیرانه rows show state as text, not as a toggle color", found.Style)
	}
}

// TestStrictModeRowExpandsInPlaceUnderStrictPrefix mirrors
// TestLockRowExpandsInPlace's own shape, but for سخت‌گیرانه: tapping a row
// must expand the same پاک‌کردن/اخطار/سکوت/مسدود choices directly beneath
// it, reporting back through panelStrictModePrefix — never
// panelLockModePrefix, which would silently bounce the admin to the
// lock's own Locks/Forward/Media/Text sub-page instead of keeping them
// here.
func TestStrictModeRowExpandsInPlaceUnderStrictPrefix(t *testing.T) {
	h := testRedesignHandler()
	page := toggleSectionPageOf(h.strictModeLocks(context.Background()), "link")

	_, plain := h.renderStrictModeSection(context.Background(), locale.Fa, 1, groupsettings.Settings{}, page, "")
	_, expanded := h.renderStrictModeSection(context.Background(), locale.Fa, 1, groupsettings.Settings{}, page, "link")

	if plain == expanded {
		t.Fatal("expanding a lock in سخت‌گیرانه changed nothing")
	}
	if !strings.Contains(expanded, panelStrictModePrefix+"link:mute") {
		t.Error("expanded سخت‌گیرانه row has no action button reporting through panelStrictModePrefix")
	}
	if strings.Contains(expanded, panelLockModePrefix+"link:") {
		t.Error("سخت‌گیرانه's expanded row must not report back through panelLockModePrefix — " +
			"that route re-renders the lock's OWN section, not this screen")
	}
	if strings.Contains(plain, panelStrictModePrefix+"link:") {
		t.Error("an unexpanded سخت‌گیرانه page is already showing an action row")
	}
}

// TestStrictModePaginationCoversEveryLock is TestEveryLockPageIsReachable's
// sibling for the new combined list: every mode-capable lock must land on
// some page, and every page must round-trip through panelStrictPageRoute.
func TestStrictModePaginationCoversEveryLock(t *testing.T) {
	h := testRedesignHandler()
	locks := h.strictModeLocks(context.Background())
	pageCount := (len(locks) + panelTogglePageSize - 1) / panelTogglePageSize
	if pageCount < 2 {
		t.Fatalf("expected سخت‌گیرانه's %d combined locks to need pagination (page size %d), got only %d page(s)",
			len(locks), panelTogglePageSize, pageCount)
	}

	seen := map[string]int{}
	for page := 0; page < pageCount; page++ {
		route := panelStrictPageRoute(page)
		if prev, dup := seen[route]; dup {
			t.Errorf("pages %d and %d share route %q", prev, page, route)
			continue
		}
		seen[route] = page
	}

	for _, l := range locks {
		page := toggleSectionPageOf(locks, l.Key)
		_, markup := h.renderStrictModeSection(context.Background(), locale.Fa, 1, groupsettings.Settings{}, page, "")
		if !strings.Contains(markup, panelStrictOpenPrefix+l.Key) {
			t.Errorf("lock %q not reachable on its own computed page %d", l.Key, page)
		}
	}
}

// TestHandleStrictModeRouteRejectsInvalidInput guards the routing gate
// handleStrictModeRoute shares with handleLockModeRoute — a malformed
// callback, an unknown lock, a lock with no action to choose (سرویس
// تلگرام), or an unrecognized mode must all be rejected as unhandled
// rather than reaching applyLockMode (and therefore h.settings, nil here).
func TestHandleStrictModeRouteRejectsInvalidInput(t *testing.T) {
	h := testRedesignHandler()
	for _, data := range []string{
		panelStrictModePrefix + "nosuchlock",      // no ":mode" suffix at all
		panelStrictModePrefix + "nosuchlock:warn", // unknown lock
		panelStrictModePrefix + "tgservice:warn",  // service lock, no mode support
		panelStrictModePrefix + "link:not-a-mode", // unrecognized mode
	} {
		_, _, _, handled := h.handleStrictModeRoute(context.Background(), locale.Fa, 1, 1, data)
		if handled {
			t.Errorf("data %q was handled, want rejected (would otherwise reach h.settings, which is nil here)", data)
		}
	}
}

// TestToggleSectionAfterChangeNeverAutoExpands is the user-facing
// invariant behind the 2026-09-03 relocation: a lock's own Locks/Forward/
// Media/Text page must never show an action row on its own anymore — every
// call into renderSectionAfterChange after a toggle press now always
// passes an empty expandedKey (panel.go), so a mode-capable lock sitting
// ON in its own section must render with no lockModeRow, no matter which
// section it belongs to.
func TestToggleSectionAfterChangeNeverAutoExpands(t *testing.T) {
	h := testRedesignHandler()
	ctx := context.Background()

	cases := []struct {
		name      string
		headerKey string
		toggles   []panelToggle
		section   string
		settings  groupsettings.Settings
	}{
		{"locks", "cmd.panel_title_locks", lockToggles, "locks", groupsettings.Settings{BlockStory: true}},
		{"fwdlocks", "cmd.panel_title_forward_locks", forwardLockToggles, "fwdlocks", groupsettings.Settings{BlockForwarded: true}},
		{"medialocks", "cmd.panel_title_media_locks", mediaLockToggles, "medialocks", groupsettings.Settings{BlockPhoto: true}},
		{"textlocks", "cmd.panel_title_text_locks", textLockToggles, "textlocks", func() groupsettings.Settings {
			zero := 0
			return groupsettings.Settings{MaxLinksAllowed: &zero}
		}()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ordered := h.sectionToggles(ctx, 1, tc.toggles)
			_, markup := h.renderSectionAfterChange(ctx, locale.Fa, 1, tc.settings, tc.headerKey, ordered, tc.section, panelRouteLocks, 0, "")
			if strings.Contains(markup, panelLockModePrefix) {
				t.Errorf("%s: rendered an action row (panelLockModePrefix present) with an empty expandedKey — "+
					"the mode picker must only ever appear inside سخت‌گیرانه now: %s", tc.name, markup)
			}
		})
	}
}

// TestStrictModeExpandedRowGetsSelectedStyle covers the 2026-09-03 user
// request: tapping a lock's row in سخت‌گیرانه must color THAT ROW so which
// one is expanded is visible at a glance — not just the fact that
// something below it changed. Reuses the registered "strict_selected"
// emoji-registry style rather than a hardcoded literal, so this pins
// "whatever locale.ButtonStyle('strict_selected') resolves to" rather than
// a magic string that would silently drift from the registry.
func TestStrictModeExpandedRowGetsSelectedStyle(t *testing.T) {
	h := testRedesignHandler()
	page := toggleSectionPageOf(h.strictModeLocks(context.Background()), "link")

	_, plain := h.renderStrictModeSection(context.Background(), locale.Fa, 1, groupsettings.Settings{}, page, "")
	_, expanded := h.renderStrictModeSection(context.Background(), locale.Fa, 1, groupsettings.Settings{}, page, "link")

	plainKB := decodePanelMarkup(t, plain)
	expandedKB := decodePanelMarkup(t, expanded)

	findRow := func(kb inlineKeyboard) *inlineButton {
		for _, row := range kb.InlineKeyboard {
			for i := range row {
				if row[i].CallbackData == panelStrictOpenPrefix+"link" {
					return &row[i]
				}
			}
		}
		return nil
	}

	plainBtn := findRow(plainKB)
	if plainBtn == nil {
		t.Fatal("link row not found on the unexpanded page")
	}
	if plainBtn.Style != "" {
		t.Errorf("unexpanded link row has Style %q, want empty — only the expanded row should be colored", plainBtn.Style)
	}

	expandedBtn := findRow(expandedKB)
	if expandedBtn == nil {
		t.Fatal("link row not found on the expanded page")
	}
	wantStyle := locale.ButtonStyle("strict_selected")
	if wantStyle == "" {
		t.Fatal("strict_selected has no Style registered — emoji.yaml/emoji.json out of sync with the test")
	}
	if expandedBtn.Style != wantStyle {
		t.Errorf("expanded link row Style = %q, want %q (strict_selected)", expandedBtn.Style, wantStyle)
	}
}

// TestStrictModeMuteExpandsDurationStepper is the mute-duration half of
// the same user request: once a lock's chosen mode is سکوت (mute), a ◀
// <duration> ▶ row must appear under the mode picker so the duration is
// adjustable in place — but only for mute, since delete/warn/ban have no
// duration concept at all.
func TestStrictModeMuteExpandsDurationStepper(t *testing.T) {
	h := testRedesignHandler()

	muteSettings := groupsettings.Settings{Policies: map[models.PolicyKey]models.PolicySpec{
		"content.link": {Enabled: true, Delete: true, Action: models.PolicyActionMute, Duration: 300},
	}}
	page := toggleSectionPageOf(h.strictModeLocks(context.Background()), "link")
	_, expanded := h.renderStrictModeSection(context.Background(), locale.Fa, 1, muteSettings, page, "link")

	if !strings.Contains(expanded, panelStrictDurationPrefix+"link:dec") || !strings.Contains(expanded, panelStrictDurationPrefix+"link:inc") {
		t.Errorf("mute lock expanded with no duration stepper (want both %q and %q buttons): %s",
			panelStrictDurationPrefix+"link:dec", panelStrictDurationPrefix+"link:inc", expanded)
	}
	wantDuration := humanDuration(locale.Fa, 300)
	if !strings.Contains(expanded, wantDuration) {
		t.Errorf("duration stepper doesn't show the configured duration %q: %s", wantDuration, expanded)
	}

	// A non-mute mode (the default, "delete") must show no stepper at all.
	_, deleteExpanded := h.renderStrictModeSection(context.Background(), locale.Fa, 1, groupsettings.Settings{}, page, "link")
	if strings.Contains(deleteExpanded, panelStrictDurationPrefix) {
		t.Errorf("a delete-mode lock rendered a duration stepper — duration only makes sense for mute: %s", deleteExpanded)
	}
}

// TestHandleStrictDurationRouteRejectsInvalidInput mirrors
// TestHandleStrictModeRouteRejectsInvalidInput's own shape for the new
// ◀/▶ route — every case here must be rejected by the routing guards
// before ever reaching applyLockModeDuration (and therefore h.settings,
// nil here).
func TestHandleStrictDurationRouteRejectsInvalidInput(t *testing.T) {
	h := testRedesignHandler()
	for _, data := range []string{
		panelStrictDurationPrefix + "link",           // no ":dir" suffix at all
		panelStrictDurationPrefix + "link:sideways",  // unrecognized direction
		panelStrictDurationPrefix + "nosuchlock:inc", // unknown lock
		panelStrictDurationPrefix + "tgservice:inc",  // service lock, no mode support
	} {
		_, _, _, handled := h.handleStrictDurationRoute(context.Background(), locale.Fa, 1, 1, data)
		if handled {
			t.Errorf("data %q was handled, want rejected (would otherwise reach h.settings, which is nil here)", data)
		}
	}
}

// TestStepDurationClampsAtBothEnds pins stepDuration's own contract: ◀ at
// the first rung and ▶ at the last rung are no-ops, not out-of-bounds
// panics or wraparounds.
func TestStepDurationClampsAtBothEnds(t *testing.T) {
	first := lockModeDurationSteps[0]
	if got := stepDuration(first, "dec"); got != first {
		t.Errorf("stepDuration(first, dec) = %d, want %d (clamped)", got, first)
	}
	last := lockModeDurationSteps[len(lockModeDurationSteps)-1]
	if got := stepDuration(last, "inc"); got != last {
		t.Errorf("stepDuration(last, inc) = %d, want %d (clamped)", got, last)
	}
	// A duration between two rungs (never chosen via ◀/▶ itself, but
	// reachable via the typed grammar's own free-form duration) must still
	// move to an adjacent rung, not jump arbitrarily.
	mid := lockModeDurationSteps[3] // 30m
	if got := stepDuration(mid+1, "inc"); got != lockModeDurationSteps[4] {
		t.Errorf("stepDuration(30m+1s, inc) = %d, want %d (next rung, 1h)", got, lockModeDurationSteps[4])
	}
}
