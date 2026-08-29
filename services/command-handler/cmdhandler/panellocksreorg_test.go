package cmdhandler

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
)

// panellocksreorg_test.go covers the 2026-08-29 locks-page reorganization
// (three back-to-back user requests): «فوروارد» became its own sub-page
// (forwardLockToggles) instead of three flat rows, every media-type lock
// moved into its own «مدیا» sub-page (mediaLockToggles), and profanity
// moved the opposite direction — out of textLockToggles into the flat
// lockToggles list.

func TestLockToggleTables_ForwardAndMediaMovedOutOfFlatList(t *testing.T) {
	for _, key := range []string{"fwd", "fwd_channel", "fwd_user", "photo", "video", "gif", "sticker", "voice", "audio", "video_note", "poll", "contact", "location", "files", "dice", "venue", "game", "animated_sticker"} {
		for _, t2 := range lockToggles {
			if t2.Key == key {
				t.Errorf("%q should no longer be in the flat lockToggles list", key)
			}
		}
	}
}

func TestLockToggleTables_ProfanityMovedIntoFlatList(t *testing.T) {
	for _, tg := range textLockToggles {
		if tg.Key == "profanity" {
			t.Error("profanity should no longer be in textLockToggles")
		}
	}
	found := false
	for _, tg := range lockToggles {
		if tg.Key == "profanity" {
			found = true
		}
	}
	if !found {
		t.Error("profanity should now be in the flat lockToggles list")
	}
}

func TestFindToggle_ResolvesForwardAndMediaTables(t *testing.T) {
	toggle, section, headerKey := findToggle("fwd_channel")
	if toggle == nil {
		t.Fatal("fwd_channel not found by findToggle")
	}
	if headerKey != "cmd.panel_title_forward_locks" {
		t.Errorf("headerKey = %q, want cmd.panel_title_forward_locks", headerKey)
	}
	if len(section) != len(forwardLockToggles) {
		t.Errorf("section length = %d, want forwardLockToggles' own length %d", len(section), len(forwardLockToggles))
	}

	toggle, _, headerKey = findToggle("photo")
	if toggle == nil {
		t.Fatal("photo not found by findToggle")
	}
	if headerKey != "cmd.panel_title_media_locks" {
		t.Errorf("headerKey = %q, want cmd.panel_title_media_locks", headerKey)
	}
}

func TestRenderLocksPage_LinksToForwardAndMediaSubPages(t *testing.T) {
	h := testRedesignHandler()
	_, markup := h.renderLocksPage(context.Background(), locale.Fa, 1, groupsettings.Settings{}, 0, "")
	if !strings.Contains(markup, panelRouteForwardLocks) {
		t.Error("locks page should link to the forward sub-page")
	}
	if !strings.Contains(markup, panelRouteMediaLocks) {
		t.Error("locks page should link to the media sub-page")
	}
}

// TestRenderForwardLocksPage_HintAppearsOnlyWhenAllIsOn pins the actual
// point of the redesign: "وقتی روی همه بزنیم دیگه پایینی‌ها عملا کارایی
// نداره" — the page must say so when «همه» is on, and say nothing of the
// sort otherwise.
func TestRenderForwardLocksPage_HintAppearsOnlyWhenAllIsOn(t *testing.T) {
	h := testRedesignHandler()

	textOff, _ := h.renderForwardLocksPage(context.Background(), locale.Fa, 1, groupsettings.Settings{}, "")
	if !strings.Contains(textOff, locale.TPlain(locale.Fa, "cmd.panel_title_forward_locks")) {
		t.Errorf("with fwd off, want the base header, got: %q", textOff)
	}
	if strings.Contains(textOff, "فعلاً اثری ندارن") {
		t.Errorf("with fwd off, must NOT show the all-active hint: %q", textOff)
	}

	textOn, _ := h.renderForwardLocksPage(context.Background(), locale.Fa, 1, groupsettings.Settings{BlockForwarded: true}, "")
	if !strings.Contains(textOn, "فعلاً اثری ندارن") {
		t.Errorf("with fwd on, want the all-active hint header, got: %q", textOn)
	}
}

// TestRenderSectionAfterChange_RoutesForwardLocksThroughTheHintRenderer
// ensures a toggle press INSIDE the forward sub-page re-renders through
// renderForwardLocksPage (so the hint stays correct) rather than falling
// through to the generic list renderer, which knows nothing about it.
func TestRenderSectionAfterChange_RoutesForwardLocksThroughTheHintRenderer(t *testing.T) {
	h := testRedesignHandler()
	settings := groupsettings.Settings{BlockForwarded: true}
	text, _ := h.renderSectionAfterChange(context.Background(), locale.Fa, 1, settings,
		"cmd.panel_title_forward_locks", forwardLockToggles, "fwdlocks", panelRouteLocks, 0, "")
	if !strings.Contains(text, "فعلاً اثری ندارن") {
		t.Errorf("expected the all-active hint header, got: %q", text)
	}
}
