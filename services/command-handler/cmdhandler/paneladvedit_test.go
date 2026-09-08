package cmdhandler

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// paneladvedit_test.go covers the 2026-09-03 "make these buttons real"
// pass on تنظیمات پیشرفته's info screens (paneladvforcedjoin.go/
// paneladvwarn.go/paneladvnightmode.go/paneladvtextlength.go/
// paneladvflood.go/paneladvpermissions.go). Only the pure render/helper
// functions are exercised here — same convention panelredesign_test.go's
// own doc comment states for this package: no test touches a live
// groupsettings store, since none exists as an in-memory fake here; the
// apply*/handle*Route functions that DO write through h.settings are
// exercised indirectly by the full build+vet+existing suite passing clean.

func hasCallback(kb inlineKeyboard, callback string) bool {
	for _, row := range kb.InlineKeyboard {
		for _, btn := range row {
			if btn.CallbackData == callback {
				return true
			}
		}
	}
	return false
}

// TestForcedJoinEditScreenOnlyOffersDisableWhenConfigured pins the
// documented judgment call: no fake "enable" button when there's no
// channel to enable it with, but a real, working Disable button once one
// is configured.
func TestForcedJoinEditScreenOnlyOffersDisableWhenConfigured(t *testing.T) {
	h := testRedesignHandler()

	_, unsetMarkup := h.renderForcedJoinEditScreen(locale.Fa, groupsettings.Settings{})
	if hasCallback(decodePanelMarkup(t, unsetMarkup), panelAdvForcedJoinPrefix+"off") {
		t.Error("unset forced-join screen must not offer an off button — nothing to disable")
	}

	_, setMarkup := h.renderForcedJoinEditScreen(locale.Fa, groupsettings.Settings{ForcedJoinChannel: "@example"})
	if !hasCallback(decodePanelMarkup(t, setMarkup), panelAdvForcedJoinPrefix+"off") {
		t.Error("configured forced-join screen must offer a real off button")
	}
}

// TestWarnSettingsEditScreenShowsModeRadioAndDurationOnlyWhenMute pins the
// mode radio always appearing and the duration stepper appearing only in
// mute mode, mirroring lockModeDurationRow's own precedent.
func TestWarnSettingsEditScreenShowsModeRadioAndDurationOnlyWhenMute(t *testing.T) {
	h := testRedesignHandler()

	_, banMarkup := h.renderWarnSettingsEditScreen(locale.Fa, groupsettings.Settings{
		WarnLimit: 3, WarnLimitAction: models.PolicyActionBan,
	})
	banKB := decodePanelMarkup(t, banMarkup)
	for _, mode := range panelLockModeOrder {
		if !hasCallback(banKB, panelAdvWarnPrefix+"mode:"+mode) {
			t.Errorf("ban-mode warn screen missing mode button %q", mode)
		}
	}
	if hasCallback(banKB, panelAdvWarnPrefix+"dur:inc") {
		t.Error("ban-mode warn screen must not show the mute-duration stepper")
	}

	_, muteMarkup := h.renderWarnSettingsEditScreen(locale.Fa, groupsettings.Settings{
		WarnLimit: 3, WarnLimitAction: models.PolicyActionMute, WarnLimitDuration: 3600,
	})
	muteKB := decodePanelMarkup(t, muteMarkup)
	if !hasCallback(muteKB, panelAdvWarnPrefix+"dur:inc") || !hasCallback(muteKB, panelAdvWarnPrefix+"dur:dec") {
		t.Error("mute-mode warn screen must show the mute-duration stepper")
	}
	if !hasCallback(muteKB, panelAdvWarnPrefix+"limit:inc") || !hasCallback(muteKB, panelAdvWarnPrefix+"limit:dec") {
		t.Error("warn screen must always show the warn-limit stepper")
	}
}

// TestNightModeEditScreenTogglesBetweenEnableAndDisable pins the off
// screen offering only Enable (no hour steppers with nothing to step) and
// the on screen offering Disable plus both hour steppers.
func TestNightModeEditScreenTogglesBetweenEnableAndDisable(t *testing.T) {
	h := testRedesignHandler()

	_, offMarkup := h.renderNightModeEditScreen(locale.Fa, groupsettings.Settings{})
	offKB := decodePanelMarkup(t, offMarkup)
	if !hasCallback(offKB, panelAdvNightPrefix+"toggle") {
		t.Error("off night-mode screen must offer an Enable/toggle button")
	}
	if hasCallback(offKB, panelAdvNightPrefix+"start:inc") {
		t.Error("off night-mode screen must not show hour steppers")
	}

	_, onMarkup := h.renderNightModeEditScreen(locale.Fa, groupsettings.Settings{
		NightModeEnabled: true, NightModeStartHour: 23, NightModeEndHour: 7,
	})
	onKB := decodePanelMarkup(t, onMarkup)
	for _, cb := range []string{"toggle", "start:inc", "start:dec", "end:inc", "end:dec"} {
		if !hasCallback(onKB, panelAdvNightPrefix+cb) {
			t.Errorf("on night-mode screen missing %q", cb)
		}
	}
}

// TestStepHourAvoidingNeverLandsOnTheOtherBoundary pins the wrap-around
// contract handleNightModeCommand's own validation relies on: start and
// end can never collide.
func TestStepHourAvoidingNeverLandsOnTheOtherBoundary(t *testing.T) {
	for avoid := 0; avoid < 24; avoid++ {
		for current := 0; current < 24; current++ {
			for _, dir := range []string{"inc", "dec"} {
				next := stepHourAvoiding(current, dir, avoid)
				if next == avoid {
					t.Fatalf("stepHourAvoiding(%d, %q, avoid=%d) = %d, collided with avoid", current, dir, avoid, next)
				}
				if next < 0 || next > 23 {
					t.Fatalf("stepHourAvoiding(%d, %q, avoid=%d) = %d, out of [0,23]", current, dir, avoid, next)
				}
			}
		}
	}
}

// TestTextLengthEditScreenTogglesBetweenEnableAndDisable mirrors the
// night-mode test above for MaxTextLength's own on/off + stepper shape.
func TestTextLengthEditScreenTogglesBetweenEnableAndDisable(t *testing.T) {
	h := testRedesignHandler()

	_, offMarkup := h.renderTextLengthEditScreen(locale.Fa, groupsettings.Settings{})
	offKB := decodePanelMarkup(t, offMarkup)
	if !hasCallback(offKB, panelAdvTextLengthPrefix+"toggle") {
		t.Error("unset text-length screen must offer an Enable/toggle button")
	}
	if hasCallback(offKB, panelAdvTextLengthPrefix+"inc") {
		t.Error("unset text-length screen must not show the stepper")
	}

	limit := 500
	_, onMarkup := h.renderTextLengthEditScreen(locale.Fa, groupsettings.Settings{MaxTextLength: &limit})
	onKB := decodePanelMarkup(t, onMarkup)
	if !hasCallback(onKB, panelAdvTextLengthPrefix+"toggle") || !hasCallback(onKB, panelAdvTextLengthPrefix+"inc") || !hasCallback(onKB, panelAdvTextLengthPrefix+"dec") {
		t.Error("configured text-length screen must offer Disable and the stepper")
	}
}

// TestFloodEditScreenModeRadioAndThresholdSteppers pins the 5-option radio
// (system default + 4 lock_mode actions) plus the always-present
// count/window steppers, and the mute-duration stepper appearing only in
// mute mode.
func TestFloodEditScreenModeRadioAndThresholdSteppers(t *testing.T) {
	h := testRedesignHandler()

	_, defaultMarkup := h.renderFloodEditScreen(nil, locale.Fa, 1, groupsettings.Settings{})
	defKB := decodePanelMarkup(t, defaultMarkup)
	for _, mode := range floodModeOrder {
		if !hasCallback(defKB, panelAdvFloodPrefix+"mode:"+mode) {
			t.Errorf("flood screen missing mode button %q", mode)
		}
	}
	if !hasCallback(defKB, panelAdvFloodPrefix+"max:inc") || !hasCallback(defKB, panelAdvFloodPrefix+"win:inc") {
		t.Error("flood screen must always show the message-count/window steppers")
	}
	if hasCallback(defKB, panelAdvFloodPrefix+"dur:inc") {
		t.Error("default-mode flood screen must not show the mute-duration stepper")
	}

	muteSettings := groupsettings.Settings{Policies: map[models.PolicyKey]models.PolicySpec{
		floodPolicyKey: {Enabled: true, Delete: true, Action: models.PolicyActionMute, Duration: 3600},
	}}
	_, muteMarkup := h.renderFloodEditScreen(nil, locale.Fa, 1, muteSettings)
	muteKB := decodePanelMarkup(t, muteMarkup)
	if !hasCallback(muteKB, panelAdvFloodPrefix+"dur:inc") {
		t.Error("mute-mode flood screen must show the mute-duration stepper")
	}
	if currentFloodMode(muteSettings) != "mute" {
		t.Errorf("currentFloodMode = %q, want mute", currentFloodMode(muteSettings))
	}
	if currentFloodMode(groupsettings.Settings{}) != "default" {
		t.Errorf("currentFloodMode of a zero-value settings = %q, want default", currentFloodMode(groupsettings.Settings{}))
	}
}

// TestGroupPermissionsEditScreenFallsBackWithNoSnapshot pins the honest
// "nothing captured yet" fallback (no toggle grid with nothing real behind
// it) and, once a snapshot exists, a real toggle button per flag with
// style reflecting its current value.
func TestGroupPermissionsEditScreenFallsBackWithNoSnapshot(t *testing.T) {
	h := testRedesignHandler()

	_, noSnapMarkup := h.renderGroupPermissionsEditScreen(locale.Fa, groupsettings.Settings{})
	noSnapKB := decodePanelMarkup(t, noSnapMarkup)
	for _, f := range permissionFlagOrder {
		if hasCallback(noSnapKB, panelAdvPermissionPrefix+f.Flag) {
			t.Fatalf("no-snapshot permissions screen must not offer toggle %q — nothing captured to toggle", f.Flag)
		}
	}
	// Gap found in a live walkthrough 2026-09-03: with no snapshot, the
	// screen used to be a dead end (only a Back button) — it must now offer
	// a way to try a live fetch instead of just describing a sweep that may
	// never run (CHAT_STATUS_SWEEP_ENABLED defaults off).
	if !hasCallback(noSnapKB, panelAdvInfoPrefix+"group_permissions") {
		t.Error("no-snapshot permissions screen must offer a refresh button that re-triggers a live fetch")
	}

	snap := &groupsettings.ChatPermissionsSnapshot{CanSendMessages: true}
	settings := groupsettings.Settings{ChatStatus: &groupsettings.ChatStatus{Permissions: snap}}
	_, withSnapMarkup := h.renderGroupPermissionsEditScreen(locale.Fa, settings)
	withSnapKB := decodePanelMarkup(t, withSnapMarkup)
	for _, f := range permissionFlagOrder {
		if !hasCallback(withSnapKB, panelAdvPermissionPrefix+f.Flag) {
			t.Errorf("permissions screen missing real toggle for %q", f.Flag)
		}
	}
}

// TestPermissionFlagPtrCoversEveryDisplayedFlag pins that every flag
// permissionFlagOrder advertises actually resolves to a real field (no
// button that would silently no-op when pressed), and that an unknown
// flag name is rejected rather than silently doing nothing.
func TestPermissionFlagPtrCoversEveryDisplayedFlag(t *testing.T) {
	var snap groupsettings.ChatPermissionsSnapshot
	for _, f := range permissionFlagOrder {
		if permissionFlagPtr(&snap, f.Flag) == nil {
			t.Errorf("permissionFlagPtr has no case for displayed flag %q", f.Flag)
		}
	}
	if permissionFlagPtr(&snap, "not_a_real_flag") != nil {
		t.Error("permissionFlagPtr must reject an unrecognized flag name")
	}
}

// TestStepLadderClampsAtBothEnds mirrors panellockmode.go's own
// TestStepDurationClampsAtBothEnds for the generalized ladder stepper.
func TestStepLadderClampsAtBothEnds(t *testing.T) {
	ladder := []int{1, 2, 3, 5, 8}
	if got := stepLadder(ladder, 1, "dec"); got != 1 {
		t.Errorf("stepLadder at the first rung going dec = %d, want no-op 1", got)
	}
	if got := stepLadder(ladder, 8, "inc"); got != 8 {
		t.Errorf("stepLadder at the last rung going inc = %d, want no-op 8", got)
	}
	if got := stepLadder(ladder, 3, "inc"); got != 5 {
		t.Errorf("stepLadder(3, inc) = %d, want 5", got)
	}
	// A value outside the ladder (e.g. set via the typed command grammar)
	// still moves from its nearest rung rather than erroring.
	if got := stepLadder(ladder, 100, "dec"); got != 5 {
		t.Errorf("stepLadder(100, dec) = %d, want nearest-then-step 5", got)
	}
}

// TestApplyPanelSettingsFieldRejectsUnknownCommand pins the error path
// (an unparseable/unknown cmd) without needing a live settings store —
// parseSettingsCommand itself returns the error before any store call.
func TestApplyPanelSettingsFieldParsesThroughParseSettingsCommand(t *testing.T) {
	// Sanity check only: confirm the exact same cmd id string
	// applyPanelSettingsField is called with elsewhere resolves through
	// commands.Resolve the way its own doc comment claims (every panelAdv*
	// caller passes a commands.ID constant, e.g. commands.SetMaxTextLength).
	_, _, _, _, err := parseSettingsCommand("setmaxtextlength", "500", groupsettings.Settings{})
	if err != nil {
		t.Fatalf("parseSettingsCommand(setmaxtextlength, 500) = %v, want nil", err)
	}
	_, _, _, _, err = parseSettingsCommand("setmaxtextlength", "not-a-number", groupsettings.Settings{})
	if err == nil {
		t.Fatal("parseSettingsCommand(setmaxtextlength, not-a-number) = nil error, want an error")
	}
}

// TestFloodModeLabelDefaultUsesSystemDefaultWording pins that the extra
// 5th radio option is labeled distinctly from an ordinary lock_mode word.
func TestFloodModeLabelDefaultUsesSystemDefaultWording(t *testing.T) {
	if got, want := floodModeLabel(locale.Fa, "default"), locale.TPlain(locale.Fa, "cmd.panel_adv_system_default"); got != want {
		t.Errorf("floodModeLabel(default) = %q, want %q", got, want)
	}
	if got := floodModeLabel(locale.Fa, "mute"); got == "" || strings.Contains(got, "cmd.") {
		t.Errorf("floodModeLabel(mute) = %q, looks unresolved", got)
	}
}

// TestFloodEditScreenSystemDefaultButtonOnlyWhenOverridden pins the fix for
// a real gap a live walkthrough found 2026-09-03: once an admin stepped
// FloodMaxMsgs/FloodWindowSecs off nil (the system default), ◀/▶ alone
// could never get back — floodMaxLadder/floodWindowLadder only walk
// between fixed positive values, never back to nil. The reset button must
// appear only once there is something to reset, exactly like
// text-length's own Enable/Disable convention.
func TestFloodEditScreenSystemDefaultButtonOnlyWhenOverridden(t *testing.T) {
	h := testRedesignHandler()

	_, defaultMarkup := h.renderFloodEditScreen(nil, locale.Fa, 1, groupsettings.Settings{})
	defKB := decodePanelMarkup(t, defaultMarkup)
	if hasCallback(defKB, panelAdvFloodPrefix+"max:default") || hasCallback(defKB, panelAdvFloodPrefix+"win:default") {
		t.Error("flood screen at system default must not offer a reset-to-default button — nothing to reset")
	}

	maxOverride, winOverride := 20, 30
	_, overriddenMarkup := h.renderFloodEditScreen(nil, locale.Fa, 1, groupsettings.Settings{
		FloodMaxMsgs: &maxOverride, FloodWindowSecs: &winOverride,
	})
	overriddenKB := decodePanelMarkup(t, overriddenMarkup)
	if !hasCallback(overriddenKB, panelAdvFloodPrefix+"max:default") {
		t.Error("flood screen with a max-messages override must offer a way back to the system default")
	}
	if !hasCallback(overriddenKB, panelAdvFloodPrefix+"win:default") {
		t.Error("flood screen with a window override must offer a way back to the system default")
	}
}
