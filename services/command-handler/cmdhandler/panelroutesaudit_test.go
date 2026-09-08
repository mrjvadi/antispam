package cmdhandler

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
)

// panelroutesaudit_test.go pins the 2026-09-03 "every button must do what
// its label promises" audit's findings, so none of them can silently come
// back.

// TestPanelPageRouteReturnsEachSectionsOwnHome — «صفحه قبل» from page 1 of
// any paginated section must land on THAT section's page 0, not on
// تنظیمات پیشرفته.
//
// panelPageRoute used to hardcode «"locks" → pnl:locks, anything else →
// pnl:adv», which was right only while locks/advanced were the sole
// paginated sections. Since the 2026-08-22/08-29 splits there are four
// more (textlocks/servicelocks/medialocks/fwdlocks), and for every one of
// them a Previous-page press would have navigated the admin out of the
// list they were reading and into a different section entirely.
func TestPanelPageRouteReturnsEachSectionsOwnHome(t *testing.T) {
	for _, tc := range []struct{ section, want string }{
		{"locks", panelRouteLocks},
		{"advanced", panelRouteAdv},
		{"textlocks", panelRouteTextLocks},
		{"servicelocks", panelRouteServiceLocks},
		{"medialocks", panelRouteMediaLocks},
		{"fwdlocks", panelRouteForwardLocks},
	} {
		if got := panelPageRoute(tc.section, 0); got != tc.want {
			t.Errorf("panelPageRoute(%q, 0) = %q, want %q", tc.section, got, tc.want)
		}
		// Page 0 must stay distinct from page 1, or the two pages share a
		// route and one of them becomes unreachable.
		if panelPageRoute(tc.section, 1) == tc.want {
			t.Errorf("%s: page 1 reuses page 0's route %q", tc.section, tc.want)
		}
	}
}

// TestEveryPagedSectionRouteIsHandled — a "pnl:pg:<section>:<page>" button
// that renderPanelRoute doesn't recognize is a button that does literally
// nothing when pressed. medialocks and fwdlocks had no case in that switch
// at all: the moment either table grew past panelTogglePageSize their
// Next-page button would have been dead on arrival.
func TestEveryPagedSectionRouteIsHandled(t *testing.T) {
	h := testRedesignHandler()
	settings := groupsettings.Settings{}
	for _, section := range []string{"locks", "advanced", "textlocks", "servicelocks", "medialocks", "fwdlocks"} {
		route := panelPageRoute(section, 1)
		if _, _, _, handled := h.renderPanelRoute(context.Background(), locale.Fa, 1, 1, route, settings); !handled {
			t.Errorf("section %q: route %q is not handled — its page-turn button does nothing", section, route)
		}
	}
}

// TestLocksPageKeepsItsCategoryEntriesOnEveryPage — قفل‌ها's sub-category
// entries (فوروارد/مدیا/قفل متن/سرویس تلگرام) are part of the section, not
// of its first page. Page 2 used to render through the bare generic
// renderToggleSectionPage, which dropped all four, so an admin who turned
// a page lost every way into the sub-lists.
func TestLocksPageKeepsItsCategoryEntriesOnEveryPage(t *testing.T) {
	h := testRedesignHandler()
	settings := groupsettings.Settings{}
	_, markup, _, handled := h.renderPanelRoute(context.Background(), locale.Fa, 1, 1, panelPageRoute("locks", 1), settings)
	if !handled {
		t.Fatal("pnl:pg:locks:1 is not handled")
	}
	for _, want := range []string{panelRouteForwardLocks, panelRouteMediaLocks, panelRouteTextLocks, panelRouteServiceLocks} {
		if !strings.Contains(markup, want) {
			t.Errorf("locks page 1 is missing category entry %q", want)
		}
	}
}

// TestLegacyAdvancedPageRoutesRenderTheCurrentSection — تنظیمات پیشرفته has
// not been a paginated toggle list since the 2026-08-29 redesign. Its two
// legacy routes are still accepted (a panel message posted before then may
// still carry the button) but must render the section as it exists TODAY,
// not the retired flat list — a screen an admin can reach from nowhere
// else and which shows none of the section's real controls.
func TestLegacyAdvancedPageRoutesRenderTheCurrentSection(t *testing.T) {
	h := testRedesignHandler()
	settings := groupsettings.Settings{}
	current, _, _, _ := h.renderPanelRoute(context.Background(), locale.Fa, 1, 1, panelRouteAdv, settings)
	for _, route := range []string{panelRouteAdvPage2, panelPagePrefix + "advanced:1"} {
		text, _, _, handled := h.renderPanelRoute(context.Background(), locale.Fa, 1, 1, route, settings)
		if !handled {
			t.Errorf("legacy route %q is no longer handled", route)
			continue
		}
		if text != current {
			t.Errorf("legacy route %q renders a different screen than %q", route, panelRouteAdv)
		}
	}
}

// TestOwnerOnlyTogglesAreNotApplicableFromGroupPanel — ownerToggles
// (tabchi/honeypot/share_patterns) are fleet-level switches /panel never
// renders a button for, but findToggle resolves them all the same, so the
// panelTogglePrefix branch used to apply them for any group admin who sent
// the callback_data by hand. "No button renders it" is not an
// authorization check.
func TestOwnerOnlyTogglesAreNotApplicableFromGroupPanel(t *testing.T) {
	h := testRedesignHandler()
	settings := groupsettings.Settings{}
	for _, tg := range ownerToggles {
		if _, _, _, handled := h.renderPanelRoute(context.Background(), locale.Fa, 1, 1, panelTogglePrefix+tg.Key, settings); handled {
			t.Errorf("owner-only toggle %q is applicable from /panel's own toggle route", tg.Key)
		}
	}
	// The guard must not have swallowed an ordinary lock along with them.
	if _, _, _, handled := h.renderPanelRoute(context.Background(), locale.Fa, 1, 1, panelTogglePrefix+"inline", settings); !handled {
		t.Error("an ordinary lock toggle stopped being handled")
	}
}

// TestTruncateListLinesAlwaysAnnouncesTheCut — لیست‌ها caps every page at
// listedUsersLimit rows. It used to do so silently, so a group with 200
// banned users saw exactly 30 with nothing on screen saying the rest
// existed.
func TestTruncateListLinesAlwaysAnnouncesTheCut(t *testing.T) {
	notice := locale.T(locale.Fa, "cmd.panel_list_truncated", listedUsersLimit)
	if notice == "cmd.panel_list_truncated" {
		t.Fatal("cmd.panel_list_truncated is missing from the catalog")
	}

	short := make([]string, listedUsersLimit)
	for i := range short {
		short[i] = "row"
	}
	if got := truncateListLines(locale.Fa, short, false); len(got) != listedUsersLimit {
		t.Errorf("an exactly-full page was altered: %d rows, want %d", len(got), listedUsersLimit)
	}

	long := make([]string, listedUsersLimit+5)
	for i := range long {
		long[i] = "row"
	}
	got := truncateListLines(locale.Fa, long, false)
	if len(got) != listedUsersLimit+1 {
		t.Fatalf("truncated page has %d lines, want %d rows + 1 notice", len(got), listedUsersLimit)
	}
	if got[len(got)-1] != notice {
		t.Errorf("last line is %q, want the truncation notice", got[len(got)-1])
	}

	// The Postgres-backed lists can only fetch a bounded window, so they
	// report the cut via moreKnown instead of an over-long slice.
	got = truncateListLines(locale.Fa, short, true)
	if len(got) != listedUsersLimit+1 || got[len(got)-1] != notice {
		t.Error("moreKnown=true did not append the truncation notice")
	}
}

// TestPVPickerAnnouncesItsCap — the private-chat group picker shows at most
// pvGroupPickerLimit groups. An admin of more than that used to be shown
// the first 20 with no indication the others existed.
func TestPVPickerAnnouncesItsCap(t *testing.T) {
	h := &Handler{}
	groupIDs := make([]int64, pvGroupPickerLimit+3)
	for i := range groupIDs {
		groupIDs[i] = int64(-1000 - i)
	}
	text, _ := h.renderPVPicker(t.Context(), locale.Fa, groupIDs)
	notice := locale.T(locale.Fa, "cmd.panelpv_pick_truncated", pvGroupPickerLimit)
	if notice == "cmd.panelpv_pick_truncated" {
		t.Fatal("cmd.panelpv_pick_truncated is missing from the catalog")
	}
	if !strings.Contains(text, notice) {
		t.Errorf("picker header does not admit it was truncated: %q", text)
	}

	full, _ := h.renderPVPicker(t.Context(), locale.Fa, groupIDs[:2])
	if strings.Contains(full, notice) {
		t.Error("an untruncated picker claims it was truncated")
	}
}
