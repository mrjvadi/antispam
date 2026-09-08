package cmdhandler

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestServiceLocksHaveNoModeMenu is the distinction the user drew: locks
// over things that must simply disappear — a Telegram service notification
// has no sender to punish — must keep their plain on/off behaviour and
// never open a "what should happen" menu.
func TestServiceLocksHaveNoModeMenu(t *testing.T) {
	for _, key := range []string{"tgservice", "join_via_link", "member_added", "video_chat", "community", "pin"} {
		if lockSupportsMode(key) {
			t.Errorf("lock %q offers an action menu, but there is no sender to act on — "+
				"it should always just delete", key)
		}
	}
}

// TestContentLocksHaveAModeMenu is the other half: a lock over something a
// person chose to send must be configurable.
func TestContentLocksHaveAModeMenu(t *testing.T) {
	for _, key := range []string{"link", "profanity", "fwd", "photo", "video", "sticker", "mention"} {
		if !lockSupportsMode(key) {
			t.Errorf("lock %q offers no action menu, so an admin cannot make it warn/mute/ban", key)
		}
	}
}

// TestCurrentLockModeDefaultsToDelete — an enabled lock with no policy
// recorded does exactly one thing, and the menu must show that truthfully
// rather than pre-selecting something it will not do.
func TestCurrentLockModeDefaultsToDelete(t *testing.T) {
	if got := currentLockMode(groupsettings.Settings{}, "link"); got != "delete" {
		t.Errorf("unconfigured lock mode = %q, want %q", got, "delete")
	}
	// A disabled spec is not a configured mode either.
	s := groupsettings.Settings{Policies: map[models.PolicyKey]models.PolicySpec{
		"content.link": {Enabled: false, Action: models.PolicyActionBan},
	}}
	if got := currentLockMode(s, "link"); got != "delete" {
		t.Errorf("disabled policy read as %q, want %q", got, "delete")
	}
}

// TestCurrentLockModeReflectsStoredPolicy — the check mark has to track the
// real stored action, or an admin cannot tell what their group is set to.
func TestCurrentLockModeReflectsStoredPolicy(t *testing.T) {
	for mode, action := range lockModeAction {
		s := groupsettings.Settings{Policies: map[models.PolicyKey]models.PolicySpec{
			"content.link": {Enabled: true, Delete: true, Action: action},
		}}
		if got := currentLockMode(s, "link"); got != mode {
			t.Errorf("stored action %q read back as mode %q, want %q", action, got, mode)
		}
	}
}

// TestLockModeRowRendersEveryOption guards the inline row: a missing
// button is a mode an admin simply cannot reach from the panel.
func TestLockModeRowRendersEveryOption(t *testing.T) {
	row := lockModeRow(locale.Fa, groupsettings.Settings{}, "link", panelLockModePrefix)
	if len(row) != len(panelLockModeOrder) {
		t.Fatalf("row has %d buttons, want %d", len(row), len(panelLockModeOrder))
	}
	for i, mode := range panelLockModeOrder {
		want := panelLockModePrefix + "link:" + mode
		if row[i].CallbackData != want {
			t.Errorf("button %d callback = %q, want %q", i, row[i].CallbackData, want)
		}
		if _, ok := lockModeAction[mode]; !ok {
			t.Errorf("row offers mode %q with no PolicyAction behind it", mode)
		}
	}
}

// TestLockModeRowMarksTheActiveMode — the check mark is the only thing that
// tells an admin what their group is actually set to.
func TestLockModeRowMarksTheActiveMode(t *testing.T) {
	s := groupsettings.Settings{Policies: map[models.PolicyKey]models.PolicySpec{
		"content.link": {Enabled: true, Delete: true, Action: models.PolicyActionMute},
	}}
	var marked []string
	for _, b := range lockModeRow(locale.Fa, s, "link", panelLockModePrefix) {
		if strings.HasPrefix(b.Text, "✅") {
			marked = append(marked, b.CallbackData)
		}
	}
	if len(marked) != 1 {
		t.Fatalf("%d buttons marked active, want exactly 1: %v", len(marked), marked)
	}
	if want := panelLockModePrefix + "link:mute"; marked[0] != want {
		t.Errorf("marked %q, want %q", marked[0], want)
	}
}

// TestLockRowExpandsInPlace is the 2026-08-22 correction itself: enabling a
// mode-capable lock must add a row to the list being viewed, not replace
// the screen. The expanded page therefore has strictly more rows than the
// same page unexpanded, and still contains every lock button.
func TestLockRowExpandsInPlace(t *testing.T) {
	// "link" moved into the text-locks sub-section; render the section it
	// actually belongs to rather than assuming a flat list.
	toggles := textLockToggles
	page := toggleSectionPageOf(toggles, "link")
	_, plain := renderToggleSectionPage(locale.Fa, groupsettings.Settings{},
		"cmd.panel_title_text_locks", toggles, "textlocks", page, "")
	_, expanded := renderToggleSectionPage(locale.Fa, groupsettings.Settings{},
		"cmd.panel_title_text_locks", toggles, "textlocks", page, "link")

	if plain == expanded {
		t.Fatal("expanding a lock changed nothing — the action row never appeared")
	}
	if !strings.Contains(expanded, panelTogglePrefix+"link") {
		t.Error("the expanded page lost the lock's own button; it should still be a list")
	}
	if !strings.Contains(expanded, panelLockModePrefix+"link:mute") {
		t.Error("the expanded page has no action row for the lock")
	}
	if strings.Contains(plain, panelLockModePrefix+"link:") {
		t.Error("an unexpanded page is already showing an action row")
	}
}

// TestEveryLockPageIsReachable is the bug the profanity report surfaced
// (2026-08-22): panelPageRoute knew only four lock pages and two advanced
// pages, and returned page 0 for anything beyond. With 53 lock toggles the
// last page had no route at all — its toggles could not be reached from the
// panel by any sequence of taps, and "next page" on the last routed page
// quietly sent the admin back to the first.
//
// This walks every page of both sections and asserts each one round-trips
// through a distinct route.
func TestEveryLockPageIsReachable(t *testing.T) {
	for _, tc := range []struct {
		section string
		toggles []panelToggle
	}{
		{"locks", lockToggles},
		{"advanced", advToggles},
	} {
		pageCount := (len(tc.toggles) + panelTogglePageSize - 1) / panelTogglePageSize
		seen := map[string]int{}
		for page := 0; page < pageCount; page++ {
			route := panelPageRoute(tc.section, page)
			if prev, dup := seen[route]; dup {
				t.Errorf("%s: pages %d and %d share route %q — page %d is unreachable",
					tc.section, prev, page, route, page)
				continue
			}
			seen[route] = page

			// Page 0 keeps its legacy constant; every other page must parse
			// back to exactly the section and page it was built for.
			if page == 0 {
				continue
			}
			gotSection, gotPage, ok := parsePanelPageRoute(route)
			if !ok {
				t.Errorf("%s page %d: route %q does not parse", tc.section, page, route)
				continue
			}
			if gotSection != tc.section || gotPage != page {
				t.Errorf("route %q parsed as (%q, %d), want (%q, %d)",
					route, gotSection, gotPage, tc.section, page)
			}
		}
		t.Logf("%s: %d toggles over %d pages, all reachable", tc.section, len(tc.toggles), pageCount)
	}
}

// TestLocksHomeShowsActiveLocksStatusLine is the 2026-09-03 UI-consistency
// fix: قفل‌ها home used to be the one screen in the "live status before
// click" family (لیست‌ها/تنظیمات پیشرفته/هوش مصنوعی already did this) with a
// bare toggle grid and no summary at all. It must now show which locks are
// currently on, using the exact same wording/computation تنظیمات پیشرفته's
// own header already trusts (activeLocksSummary), and must say so honestly
// when nothing is on rather than showing an empty list.
func TestLocksHomeShowsActiveLocksStatusLine(t *testing.T) {
	h := testRedesignHandler()

	photoLabel, _, _ := findToggle("photo")
	if photoLabel == nil {
		t.Fatal("photo toggle not found")
	}
	on := groupsettings.Settings{BlockPhoto: true}
	text, _ := h.renderLocksPage(context.Background(), locale.Fa, 1, on, 0, "")
	if !strings.Contains(text, photoLabel.Label(locale.Fa)) {
		t.Errorf("locks home should list the enabled photo lock by name: %q", text)
	}
	if !strings.Contains(text, locale.TPlain(locale.Fa, "cmd.panel_adv_status_active_locks")) {
		t.Errorf("locks home should carry the same %q line تنظیمات پیشرفته uses: %q",
			"cmd.panel_adv_status_active_locks", text)
	}

	// profanity defaults to on (nil BlockProfanity reads as enabled), so it
	// must be explicitly disabled to reach a truly empty active-locks state.
	off := false
	text, _ = h.renderLocksPage(context.Background(), locale.Fa, 1, groupsettings.Settings{BlockProfanity: &off}, 0, "")
	if !strings.Contains(text, locale.TPlain(locale.Fa, "cmd.panel_adv_status_active_locks_empty")) {
		t.Errorf("a group with no locks enabled should show the shared empty-locks placeholder: %q", text)
	}
}

// TestProfanityIsConfigurable is the user-facing shape of the same report:
// the profanity lock must be present in the panel, togglable, and able to
// carry an action mode.
func TestProfanityIsConfigurable(t *testing.T) {
	toggle, _, header := findToggle("profanity")
	if toggle == nil {
		t.Fatal("the profanity lock is not in the panel at all")
	}
	// Since 2026-08-29 profanity moved BACK into the flat main locks list
	// ("قفل کلمات رکیک هم بیا تو صفحه اصلی" — see lockToggles' own doc
	// comment in panel.go), superseding the 2026-08-22 move into its own
	// «قفل متن» entry this test used to check for.
	if header != "cmd.panel_title_locks" {
		t.Errorf("profanity sits under %q, want the main locks section", header)
	}
	if !lockSupportsMode("profanity") {
		t.Error("profanity offers no action row, so it can only ever delete")
	}

	// Togglable in both directions, and defaulting to on.
	var s groupsettings.Settings
	if !toggle.Get(s) {
		t.Error("profanity is off by default; it is meant to be on unless disabled")
	}
	toggle.Set(&s, false)
	if toggle.Get(s) {
		t.Error("turning profanity off did not stick")
	}
	toggle.Set(&s, true)
	if !toggle.Get(s) {
		t.Error("turning profanity back on did not stick")
	}
}

// TestEveryToggleHasAReadableLabel guards the button text itself
// (2026-08-23). Three ways a label goes wrong, all of which shipped at some
// point: it renders as its own locale key, it renders as the raw toggle key,
// or it is long enough to wrap on a two-per-row keyboard and push the row
// out of shape.
func TestEveryToggleHasAReadableLabel(t *testing.T) {
	// Telegram wraps rather than truncates, so the cost of a long label is a
	// ragged keyboard, not lost text. 26 is comfortably past the longest
	// deliberate label and well short of a wrap on a narrow phone.
	const maxLabelRunes = 26

	sections := map[string][]panelToggle{
		"locks": lockToggles, "text": textLockToggles,
		"service": serviceLockToggles, "advanced": advToggles, "owner": ownerToggles,
	}
	for _, lang := range []locale.Lang{locale.Fa, locale.En} {
		for section, toggles := range sections {
			for _, tg := range toggles {
				label := tg.Label(lang)
				switch {
				case label == "":
					t.Errorf("%s/%s [%s]: empty label", lang, section, tg.Key)
				case label == tg.LabelKey:
					t.Errorf("%s/%s [%s]: label rendered as its own locale key %q — "+
						"the catalog entry is missing", lang, section, tg.Key, label)
				case label == tg.Key:
					t.Errorf("%s/%s [%s]: label fell through to the raw toggle key",
						lang, section, tg.Key)
				case len([]rune(label)) > maxLabelRunes:
					t.Errorf("%s/%s [%s]: label is %d runes (%q) — it will wrap and "+
						"skew the row", lang, section, tg.Key, len([]rune(label)), label)
				}
			}
		}
	}
}

// TestButtonLabelsAreAlsoTypeable — what a button says should be something a
// person can type. Anyone reading «ورود ربات» off a button and typing
// «قفل ورود ربات» should get the lock they just looked at.
func TestButtonLabelsAreAlsoTypeable(t *testing.T) {
	for _, tg := range append(append([]panelToggle{}, lockToggles...), textLockToggles...) {
		label := tg.Label(locale.Fa)
		got, ok := resolveLockToggleWord(label)
		if !ok || got == nil {
			t.Errorf("[%s] button reads %q, but typing that resolves to no lock", tg.Key, label)
			continue
		}
		if got.Key != tg.Key {
			t.Errorf("[%s] button reads %q, which resolves to a different lock (%s)",
				tg.Key, label, got.Key)
		}
	}
}

// TestSectionRoutingCoversEveryHeaderKey guards the pairing findToggle
// (panel.go) / sectionRouting (this file) — two independently-maintained
// switches that must agree on every headerKey findToggle can return.
// sectionRouting silently falls back to "advanced" on an unrecognized
// header key rather than failing loudly (panellockmode.go's own doc
// comment on sectionRouting explains why: three render call sites all
// need *some* section to re-render, so silence-and-guess was chosen over
// a crash). That means a new toggle table or a renamed header key could
// drift the two switches apart with no visible symptom until an admin
// presses a toggle in the new section and lands back on the wrong page —
// this test converts that silent drift into a build-time failure instead.
func TestSectionRoutingCoversEveryHeaderKey(t *testing.T) {
	// cmd.superpanel_group_title (ownerToggles) is deliberately exempt:
	// superpanel.go renders that table via its own direct
	// renderToggleSectionPage(..., "superpanel", ...) call, never through
	// sectionRouting — see superpanel.go's renderSuperAdminGroupPanel.
	// findToggle still returns this header key (it searches ownerToggles
	// too), so without this exemption every run would flag a "gap" that
	// isn't reachable in practice.
	const exempt = "cmd.superpanel_group_title"

	seen := map[string]bool{}
	all := append(append(append(append(append([]panelToggle{}, lockToggles...), textLockToggles...), serviceLockToggles...), ownerToggles...), advToggles...)
	for _, tg := range all {
		_, _, headerKey := findToggle(tg.Key)
		if headerKey == "" {
			t.Errorf("findToggle(%q) returned an empty header key", tg.Key)
			continue
		}
		if seen[headerKey] || headerKey == exempt {
			continue
		}
		seen[headerKey] = true

		section, _ := sectionRouting(headerKey)
		if headerKey != "cmd.panel_title_locks" && headerKey != "cmd.panel_title_text_locks" &&
			headerKey != "cmd.panel_title_service_locks" && headerKey != "cmd.panel_title_advanced" &&
			section == "advanced" {
			t.Errorf("sectionRouting(%q) fell through to its \"advanced\" default — "+
				"add an explicit case for this header key", headerKey)
		}
	}
}
