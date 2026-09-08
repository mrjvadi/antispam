package cmdhandler

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
)

// paneladvgroupcleanup_test.go covers پاکسازی گروه's own panel-side rules.
// Only pure functions are exercised here — same convention
// paneladvedit_test.go's own doc comment states for this package: no fake
// groupsettings store exists, so handleGroupCleanupEditRoute (which calls
// h.settings.Get) is exercised indirectly by the full build+vet+existing
// suite passing clean, not directly here.

// TestGroupCleanupZeroSlotsIsTheDefaultAndNeverOffersRemove pins "ships
// disabled by default": a group with no configured settings at all (the
// zero value groupsettings.Settings{} every pre-existing group already
// has) renders the OFF body and offers only the Add button, never a
// remove/stepper row for a slot that doesn't exist.
func TestGroupCleanupZeroSlotsIsTheDefaultAndNeverOffersRemove(t *testing.T) {
	h := testRedesignHandler()
	body, markup := h.renderGroupCleanupEditScreen(locale.Fa, groupsettings.Settings{})

	if !strings.Contains(body, locale.TPlain(locale.Fa, "cmd.panel_adv_info_group_cleanup_off")[:10]) {
		t.Errorf("expected the OFF body for zero slots, got %q", body)
	}
	kb := decodePanelMarkup(t, markup)
	if !hasCallback(kb, panelAdvCleanupPrefix+"add") {
		t.Error("expected an Add button when no slots are configured")
	}
	for _, row := range kb.InlineKeyboard {
		for _, btn := range row {
			if strings.HasPrefix(btn.CallbackData, panelAdvCleanupPrefix+"remove:") {
				t.Errorf("did not expect any remove button with zero slots configured: %+v", btn)
			}
		}
	}
}

// TestGroupCleanupFiveSlotCapHidesAddButton pins the product's explicit
// "up to 5" cap at the UI level: once 5 slots are configured, the Add
// button must not be offered at all (handleGroupCleanupEditRoute's own
// "add" branch enforces the same cap server-side, defense in depth).
func TestGroupCleanupFiveSlotCapHidesAddButton(t *testing.T) {
	h := testRedesignHandler()
	settings := groupsettings.Settings{GroupCleanupHours: []int{0, 4, 8, 12, 16}}
	if len(settings.GroupCleanupHours) != maxGroupCleanupSlots {
		t.Fatalf("test setup: expected exactly %d slots, got %d", maxGroupCleanupSlots, len(settings.GroupCleanupHours))
	}

	_, markup := h.renderGroupCleanupEditScreen(locale.Fa, settings)
	kb := decodePanelMarkup(t, markup)
	if hasCallback(kb, panelAdvCleanupPrefix+"add") {
		t.Error("expected no Add button once the 5-slot cap is reached")
	}

	// One below the cap must still offer it.
	_, markup = h.renderGroupCleanupEditScreen(locale.Fa, groupsettings.Settings{GroupCleanupHours: []int{0, 4, 8, 12}})
	if !hasCallback(decodePanelMarkup(t, markup), panelAdvCleanupPrefix+"add") {
		t.Error("expected an Add button with 4 of 5 slots configured")
	}
}

// TestGroupCleanupRenderShowsStepperAndRemoveForEachConfiguredSlot pins
// that every configured hour gets both its own stepper and its own remove
// button, addressed by that exact hour value.
func TestGroupCleanupRenderShowsStepperAndRemoveForEachConfiguredSlot(t *testing.T) {
	h := testRedesignHandler()
	_, markup := h.renderGroupCleanupEditScreen(locale.Fa, groupsettings.Settings{GroupCleanupHours: []int{4, 20}})
	kb := decodePanelMarkup(t, markup)

	for _, hour := range []string{"4", "20"} {
		if !hasCallback(kb, panelAdvCleanupPrefix+"hour:"+hour+":inc") {
			t.Errorf("missing inc stepper for hour %s", hour)
		}
		if !hasCallback(kb, panelAdvCleanupPrefix+"hour:"+hour+":dec") {
			t.Errorf("missing dec stepper for hour %s", hour)
		}
		if !hasCallback(kb, panelAdvCleanupPrefix+"remove:"+hour) {
			t.Errorf("missing remove button for hour %s", hour)
		}
	}
}

func TestFirstFreeCleanupHour_PicksDefaultWhenFree(t *testing.T) {
	got := firstFreeCleanupHour(nil)
	if got != defaultGroupCleanupHour {
		t.Fatalf("expected default hour %d with no existing slots, got %d", defaultGroupCleanupHour, got)
	}
}

func TestFirstFreeCleanupHour_SkipsUsedHoursAndWraps(t *testing.T) {
	// Occupy the default hour and its immediate neighbors.
	used := []int{defaultGroupCleanupHour, defaultGroupCleanupHour + 1, defaultGroupCleanupHour + 2}
	got := firstFreeCleanupHour(used)
	if got != defaultGroupCleanupHour+3 {
		t.Fatalf("expected %d, got %d", defaultGroupCleanupHour+3, got)
	}

	// Occupy every hour but one — must still find that single free hour by
	// wrapping past midnight.
	all := make([]int, 0, 23)
	for h := 0; h < 24; h++ {
		if h != 17 {
			all = append(all, h)
		}
	}
	if got := firstFreeCleanupHour(all); got != 17 {
		t.Fatalf("expected the single free hour 17, got %d", got)
	}
}

func TestStepHourAvoidingSet_IncDecWrapAndSkip(t *testing.T) {
	avoid := map[int]bool{5: true}

	if got := stepHourAvoidingSet(4, "inc", avoid); got != 6 {
		t.Fatalf("inc: expected to skip avoided hour 5 and land on 6, got %d", got)
	}
	if got := stepHourAvoidingSet(0, "dec", avoid); got != 23 {
		t.Fatalf("dec: expected wraparound to 23, got %d", got)
	}
	if got := stepHourAvoidingSet(6, "dec", avoid); got != 4 {
		t.Fatalf("dec: expected to skip avoided hour 5 and land on 4, got %d", got)
	}
}
