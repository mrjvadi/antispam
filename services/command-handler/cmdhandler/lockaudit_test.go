package cmdhandler

import (
	"reflect"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// lockaudit_test.go checks every lock in the panel against the rules this
// project has accumulated, rather than checking one lock at a time and
// hoping the rest match.
//
// Each rule below is here because its absence already shipped a bug:
// profanity that would not switch off, locks stranded on an unreachable
// page, action modes pointing at toggles that did not exist, buttons
// showing a raw locale key.

// allToggleSections is every table the panel renders. A new table that is
// not listed here escapes every check in this file, which is why the count
// is asserted rather than left implicit.
func allToggleSections() map[string][]panelToggle {
	return map[string][]panelToggle{
		"locks":   lockToggles,
		"text":    textLockToggles,
		"service": serviceLockToggles,
		"adv":     advToggles,
		"owner":   ownerToggles,
	}
}

// fieldSetBy reports which Settings field a toggle's Set writes, found by
// flipping it on a zero value and diffing. A toggle whose Set touches
// nothing is inert — it would appear to work and change no behaviour.
func fieldSetBy(t *testing.T, tg panelToggle) string {
	t.Helper()
	var before, after groupsettings.Settings
	tg.Set(&after, true)
	bv, av := reflect.ValueOf(before), reflect.ValueOf(after)
	for i := 0; i < bv.NumField(); i++ {
		if !reflect.DeepEqual(bv.Field(i).Interface(), av.Field(i).Interface()) {
			return bv.Type().Field(i).Name
		}
	}
	return ""
}

// TestEveryToggleWritesAField — the inert-toggle check.
func TestEveryToggleWritesAField(t *testing.T) {
	for section, toggles := range allToggleSections() {
		for _, tg := range toggles {
			if fieldSetBy(t, tg) == "" {
				t.Errorf("%s/%s: Set() changes no Settings field — the button would "+
					"appear to work and do nothing", section, tg.Key)
			}
		}
	}
}

// TestEveryToggleRoundTripsBothWays — Get must read back what Set wrote, in
// both directions. A toggle whose pair disagrees is the shape of the
// profanity bug: pressing it looked like a no-op.
func TestEveryToggleRoundTripsBothWays(t *testing.T) {
	for section, toggles := range allToggleSections() {
		for _, tg := range toggles {
			var s groupsettings.Settings
			tg.Set(&s, true)
			if !tg.Get(s) {
				t.Errorf("%s/%s: Set(true) then Get() reads false", section, tg.Key)
			}
			tg.Set(&s, false)
			if tg.Get(s) {
				t.Errorf("%s/%s: Set(false) then Get() reads true — this lock cannot "+
					"be switched off", section, tg.Key)
			}
		}
	}
}

// TestEveryToggleKeyIsUnique — two toggles sharing a key means one of them
// is unreachable: findToggle returns the first, so the second's button
// silently drives the first's setting.
func TestEveryToggleKeyIsUnique(t *testing.T) {
	seen := map[string]string{}
	for section, toggles := range allToggleSections() {
		for _, tg := range toggles {
			if prev, dup := seen[tg.Key]; dup {
				t.Errorf("toggle key %q appears in both %q and %q — one of the two "+
					"buttons drives the other's setting", tg.Key, prev, section)
			}
			seen[tg.Key] = section
		}
	}
}

// TestFindToggleFindsEveryToggle — findToggle is what both the panel
// callback and the typed command go through. A toggle it cannot find has a
// button that does nothing.
func TestFindToggleFindsEveryToggle(t *testing.T) {
	for section, toggles := range allToggleSections() {
		for _, tg := range toggles {
			got, sectionSlice, header := findToggle(tg.Key)
			if got == nil {
				t.Errorf("%s/%s: findToggle cannot find it — its button is dead",
					section, tg.Key)
				continue
			}
			if got.Key != tg.Key {
				t.Errorf("%s/%s: findToggle returned %q", section, tg.Key, got.Key)
			}
			if len(sectionSlice) == 0 || header == "" {
				t.Errorf("%s/%s: findToggle returned no section/header, so a press "+
					"cannot re-render the list it came from", section, tg.Key)
			}
		}
	}
}

// TestModeCapableLocksResolveToARealPolicy — a mode written for a policy key
// no rule ever sets is stored and never consulted. That is dead config with
// no error anywhere, and it is why lock modes did nothing when they shipped.
func TestModeCapableLocksResolveToARealPolicy(t *testing.T) {
	for section, toggles := range allToggleSections() {
		for _, tg := range toggles {
			if !lockSupportsMode(tg.Key) {
				continue
			}
			policyKey, ok := toggleKeyToPolicyKey[tg.Key]
			if !ok || policyKey == "" {
				t.Errorf("%s/%s: reports mode support with no policy key", section, tg.Key)
				continue
			}
			// And the mode must round-trip: what applyLockMode would store
			// has to read back as the same mode.
			for mode, action := range lockModeAction {
				s := groupsettings.Settings{Policies: map[models.PolicyKey]models.PolicySpec{
					policyKey: {Enabled: true, Delete: true, Action: action},
				}}
				if got := currentLockMode(s, tg.Key); got != mode {
					t.Errorf("%s/%s: stored mode %q reads back as %q", section, tg.Key, mode, got)
				}
			}
		}
	}
}

// TestServiceLocksNeverOfferAMode — a Telegram service notice has no sender
// to warn, mute or ban, so offering the choice would present an action the
// bot cannot carry out.
func TestServiceLocksNeverOfferAMode(t *testing.T) {
	for _, tg := range serviceLockToggles {
		if lockSupportsMode(tg.Key) {
			t.Errorf("service lock %q offers an action row, but there is nobody to act on",
				tg.Key)
		}
	}
}

// TestEveryLockIsReachableInThePanel — a lock on a page with no route
// cannot be reached by any sequence of taps.
func TestEveryLockIsReachableInThePanel(t *testing.T) {
	for _, sec := range []struct {
		name    string
		toggles []panelToggle
	}{
		{"locks", lockToggles}, {"advanced", advToggles},
		{"textlocks", textLockToggles}, {"servicelocks", serviceLockToggles},
	} {
		pages := (len(sec.toggles) + panelTogglePageSize - 1) / panelTogglePageSize
		seen := map[string]bool{}
		for p := 0; p < pages; p++ {
			r := panelPageRoute(sec.name, p)
			if seen[r] {
				t.Errorf("%s: page %d reuses an earlier page's route (%q) — the toggles "+
					"on it cannot be reached", sec.name, p, r)
			}
			seen[r] = true
		}
	}
}

// TestUnconfiguredLockDeletesAndNothingElse restates, from the panel's side,
// the guarantee tests/unit/models pins from the rule engine's: turning a
// lock on must not silently arm a punishment.
func TestUnconfiguredLockDeletesAndNothingElse(t *testing.T) {
	var s groupsettings.Settings
	for _, tg := range append(append([]panelToggle{}, lockToggles...), textLockToggles...) {
		tg.Set(&s, true)
		if !lockSupportsMode(tg.Key) {
			continue
		}
		if got := currentLockMode(s, tg.Key); got != "delete" {
			t.Errorf("%s: freshly enabled lock already reports mode %q, want delete",
				tg.Key, got)
		}
	}
}

// TestEveryLockHasHelpText — the panel's own help tree renders one entry per
// lock; a missing one shows the raw locale key.
func TestEveryLockHasHelpText(t *testing.T) {
	for _, lang := range []locale.Lang{locale.Fa, locale.En} {
		for section, toggles := range allToggleSections() {
			for _, tg := range toggles {
				key := "cmd.help_lock_" + tg.Key
				if got := locale.TPlain(lang, key); got == key {
					t.Errorf("%s/%s [%s]: no help text (%s)", lang, section, tg.Key, key)
				}
			}
		}
	}
}
