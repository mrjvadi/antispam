package cmdhandler

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
)

func TestLifetimeCurrentLabel(t *testing.T) {
	cases := []struct {
		name    string
		current *groupsettings.MessageLifetimePolicy
		wantKey string
	}{
		{"nil is unset", nil, "cmd.panel_lifetime_state_unset"},
		{"keep matches preset", &groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeKeep}, "cmd.panel_lifetime_preset_keep"},
		{"30s matches preset", &groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeDeleteAfter, DeleteAfterSeconds: intPtr(30)}, "cmd.panel_lifetime_preset_30s"},
		{"1h matches preset", &groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeDeleteAfter, DeleteAfterSeconds: intPtr(3600)}, "cmd.panel_lifetime_preset_1h"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := lifetimeCurrentLabel(locale.DefaultLang, c.current)
			want := locale.TPlain(locale.DefaultLang, c.wantKey)
			if got != want {
				t.Errorf("lifetimeCurrentLabel = %q, want %q (key %s)", got, want, c.wantKey)
			}
		})
	}
}

func TestLifetimeCurrentLabel_NonPresetValueFallsBackToCustom(t *testing.T) {
	current := &groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeDeleteAfter, DeleteAfterSeconds: intPtr(45)}
	got := lifetimeCurrentLabel(locale.DefaultLang, current)
	if !strings.Contains(got, "45") {
		t.Errorf("lifetimeCurrentLabel for a non-preset 45s value = %q, want it to mention 45", got)
	}
}

func TestLifetimeCurrentLabel_SessionModeIsNotAPreset(t *testing.T) {
	// Session mode isn't offered by any panel preset (no producer sets it
	// via this panel), so a stored session value should not false-match
	// any delete_after/keep preset and should fall back to "unset" rather
	// than mislabeling it.
	current := &groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeSession}
	got := lifetimeCurrentLabel(locale.DefaultLang, current)
	want := locale.TPlain(locale.DefaultLang, "cmd.panel_lifetime_state_unset")
	if got != want {
		t.Errorf("lifetimeCurrentLabel(session) = %q, want fallback %q", got, want)
	}
}

func TestRenderLifetimeSection_HasEveryPresetAndBackRoute(t *testing.T) {
	_, markup := renderLifetimeSection(locale.DefaultLang, groupsettings.Settings{})
	keyboard := decodePanelMarkup(t, markup)

	var routes []string
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			routes = append(routes, button.CallbackData)
		}
	}

	// Back goes to تنظیمات پیشرفته (panelRouteAdv), رسانه موقت's real
	// immediate parent — not panelRouteHome (bug found by a structural
	// audit: this used to hardcode panelRouteHome).
	want := map[string]bool{panelRouteAdv: true}
	for _, p := range lifetimePresets {
		want[panelLifetimeSetPrefix+p.Key] = true
	}
	for _, r := range routes {
		delete(want, r)
	}
	if len(want) != 0 {
		t.Errorf("lifetime section is missing routes: %v", want)
	}
	if strings.Contains(markup, panelRouteHome) {
		t.Errorf("lifetime section's back button should no longer route straight to panelRouteHome: %q", markup)
	}
}

func TestRenderLifetimeSection_HeaderReflectsCurrentState(t *testing.T) {
	settings := groupsettings.Settings{MessageLifetimeDefault: &groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeDeleteAfter, DeleteAfterSeconds: intPtr(60)}}
	text, _ := renderLifetimeSection(locale.DefaultLang, settings)
	wantLabel := locale.TPlain(locale.DefaultLang, "cmd.panel_lifetime_preset_1m")
	if !strings.Contains(text, wantLabel) {
		t.Errorf("lifetime section header %q does not mention current state %q", text, wantLabel)
	}
}

func TestLifetimePresets_AllValidateWithinDefaultBounds(t *testing.T) {
	for _, p := range lifetimePresets {
		if err := p.Policy.Validate(groupsettings.DefaultPlatformLifetimeBounds); err != nil {
			t.Errorf("preset %q fails Validate: %v", p.Key, err)
		}
	}
}
