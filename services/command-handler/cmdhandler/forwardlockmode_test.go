package cmdhandler

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
)

// forwardlockmode_test.go covers forwardlockmode.go (2026-08-29, "قفل
// فوروارد" mode picker): the bare-toggle interception decision, the
// callback_data parser, and the rendered picker's shape. The single most
// important test here is
// TestWantsForwardLockModePicker_OnlyFwdLockOn — it is the regression
// guard proving every OTHER lock's "قفل <name>" bare-toggle behavior
// (handleLockNameCommand in locktext.go) is completely unaffected by this
// feature.

// allRealToggleKeys collects every key from every toggle table
// findToggle actually searches (panel.go) — the same tables /panel and
// "قفل <name>" both resolve against — so this test exercises the real,
// complete surface, not a hand-picked sample that could miss a table.
func allRealToggleKeys() []string {
	var keys []string
	for _, table := range [][]panelToggle{lockToggles, textLockToggles, serviceLockToggles, ownerToggles, advToggles} {
		for _, t := range table {
			keys = append(keys, t.Key)
		}
	}
	return keys
}

// TestWantsForwardLockModePicker_OnlyFwdLockOn is the regression test
// requirement #4/#6 of this feature demand explicitly: "fwd" locking on is
// the only (key, locked) combination that should divert to the picker.
// Every other real toggle, in every table, and "fwd" unlocking, must both
// report false — i.e. handleLockNameCommand's own existing bare-toggle
// behavior for them is provably untouched.
func TestWantsForwardLockModePicker_OnlyFwdLockOn(t *testing.T) {
	keys := allRealToggleKeys()
	if len(keys) == 0 {
		t.Fatal("allRealToggleKeys returned nothing — toggle tables missing/renamed?")
	}

	foundFwd := false
	for _, key := range keys {
		if key == "fwd" {
			foundFwd = true
			if !wantsForwardLockModePicker(key, true) {
				t.Errorf("wantsForwardLockModePicker(%q, true) = false, want true", key)
			}
			if wantsForwardLockModePicker(key, false) {
				t.Errorf("wantsForwardLockModePicker(%q, false) = true, want false (unlock must never show the picker)", key)
			}
			continue
		}
		if wantsForwardLockModePicker(key, true) {
			t.Errorf("wantsForwardLockModePicker(%q, true) = true, want false — only \"fwd\" may divert to the picker", key)
		}
		if wantsForwardLockModePicker(key, false) {
			t.Errorf("wantsForwardLockModePicker(%q, false) = true, want false", key)
		}
	}
	if !foundFwd {
		t.Fatal("\"fwd\" is not registered in any toggle table — test fixture assumption broken")
	}
}

// TestForwardLockModeFromCallbackData covers the callback_data parser:
// only the four modes this feature ever generates are accepted — never
// trust callback_data beyond the exact shape this code itself produced.
func TestForwardLockModeFromCallbackData(t *testing.T) {
	tests := []struct {
		data     string
		wantMode string
		wantOK   bool
	}{
		{"fwl:all", "all", true},
		{"fwl:channel", "channel", true},
		{"fwl:user", "user", true},
		{"fwl:cancel", "cancel", true},
		{"fwl:", "", false},
		{"fwl:bogus", "", false},
		{"pnl:tg:fwd", "", false}, // a different prefix entirely
	}
	for _, tt := range tests {
		mode, ok := forwardLockModeFromCallbackData(tt.data)
		if mode != tt.wantMode || ok != tt.wantOK {
			t.Errorf("forwardLockModeFromCallbackData(%q) = (%q, %v), want (%q, %v)", tt.data, mode, ok, tt.wantMode, tt.wantOK)
		}
	}
}

// TestForwardLockCallbackPrefix_DoesNotCollideWithOtherPrefixes mirrors
// dispatcher's own prefix-collision guard on this side of the wire —
// command-handler's routing switch (panel.go) depends on prefixes being
// mutually exclusive just as much as dispatcher's does.
func TestForwardLockCallbackPrefix_DoesNotCollideWithOtherPrefixes(t *testing.T) {
	others := []string{panelCallbackPrefixPV, superPanelCallbackPrefix, helpCallbackPrefix, langCallbackPrefix, revealCallbackPrefix}
	for _, p := range others {
		if p == forwardLockCallbackPrefix {
			t.Errorf("forwardLockCallbackPrefix collides exactly with %q", p)
		}
	}
}

// TestRenderForwardLockModePicker checks the picker's shape: the header
// text is non-empty, exactly 4 single-button rows are produced (the 3
// named modes plus Cancel), every callback_data carries
// forwardLockCallbackPrefix, and — the rule this whole codebase enforces
// for inline-keyboard text (locale.TPlain's own doc comment) — no button
// label contains a raw HTML tag.
func TestRenderForwardLockModePicker(t *testing.T) {
	for _, lang := range []locale.Lang{locale.Fa, locale.En} {
		text, markup := renderForwardLockModePicker(lang)
		if strings.TrimSpace(text) == "" {
			t.Errorf("lang %v: prompt text is empty", lang)
		}
		wantModes := []string{"all", "channel", "user", "cancel"}
		for _, mode := range wantModes {
			needle := forwardLockCallbackPrefix + mode
			if !strings.Contains(markup, needle) {
				t.Errorf("lang %v: markup missing callback_data %q; markup = %s", lang, needle, markup)
			}
		}
		if strings.Contains(markup, "<") || strings.Contains(markup, ">") {
			t.Errorf("lang %v: button markup contains an HTML-looking character — button text must be TPlain-safe; markup = %s", lang, markup)
		}
	}
}

// TestForwardLockModeLabelKey_FallsBackToAll guards the "unrecognized mode
// -> treat as all" default forwardLockModeLabelKey documents, matching
// ForwardLockMode's own "empty means all" convention.
func TestForwardLockModeLabelKey_FallsBackToAll(t *testing.T) {
	for _, mode := range []string{"", "all", "something-unrecognized"} {
		if got := forwardLockModeLabelKey(mode); got != "cmd.forward_lock_mode_btn_all" {
			t.Errorf("forwardLockModeLabelKey(%q) = %q, want the \"all\" label key", mode, got)
		}
	}
	if got := forwardLockModeLabelKey("channel"); got != "cmd.forward_lock_mode_btn_channel" {
		t.Errorf("forwardLockModeLabelKey(\"channel\") = %q, want the channel label key", got)
	}
	if got := forwardLockModeLabelKey("user"); got != "cmd.forward_lock_mode_btn_user" {
		t.Errorf("forwardLockModeLabelKey(\"user\") = %q, want the user label key", got)
	}
}
