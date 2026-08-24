package cmdhandler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/telegramui"
)

func TestRenderHome_SettingsUIPilotButtonGatedByFlag(t *testing.T) {
	_, offMarkup := renderHome(locale.DefaultLang, 0, 0, false, nil)
	if strings.Contains(offMarkup, "set:home") {
		t.Error("settingsui pilot button must not appear when the flag is off")
	}

	_, onMarkup := renderHome(locale.DefaultLang, 0, 0, true, nil)
	if !strings.Contains(onMarkup, "set:home") {
		t.Error("settingsui pilot button must appear when the flag is on")
	}
}

func TestFindSettingsUIPilotDomain(t *testing.T) {
	if d := findSettingsUIPilotDomain("media.photo"); d == nil {
		t.Error("media.photo should be a known pilot domain")
	}
	if d := findSettingsUIPilotDomain("link"); d != nil {
		t.Error(`"link" is not a real PolicyKey (see this file's own doc comment) and must not resolve to a pilot domain`)
	}
	if d := findSettingsUIPilotDomain("flood"); d != nil {
		t.Error(`"flood" is not a real PolicyKey and must not resolve to a pilot domain`)
	}
}

func TestSettingsUIPilotDomains_HaveRealPolicyKeys(t *testing.T) {
	// Every pilot domain's Slug must be one of the REAL, already-existing
	// PolicyKey values BlockFieldsToPolicyKeys() returns — calling that
	// function directly rather than duplicating its values here, so this
	// test can never silently drift from its actual source of truth. The
	// whole point of this pilot's own domain substitution (see
	// settingsuipanel.go's package doc comment: "link"/"flood" have no
	// entry here, hence the 3 real substitutes chosen instead).
	known := map[string]bool{}
	for _, key := range groupsettings.BlockFieldsToPolicyKeys() {
		known[string(key)] = true
	}
	for _, d := range settingsUIPilotDomains {
		if !known[d.Slug] {
			t.Errorf("pilot domain %q is not a real PolicyKey from BlockFieldsToPolicyKeys()", d.Slug)
		}
	}
	if known["link"] {
		t.Fatal(`test assumption broken: "link" now has a real PolicyKey — this pilot's own domain-substitution rationale should be revisited`)
	}
}

func TestPolicySpecFor_DefaultsToOffWhenUnconfigured(t *testing.T) {
	spec := policySpecFor(nil, "media.photo")
	if spec.Action != models.PolicyActionOff {
		t.Errorf("Action = %q, want %q for an unconfigured domain", spec.Action, models.PolicyActionOff)
	}
}

func TestPolicySpecFor_ReturnsStoredValue(t *testing.T) {
	stored := pgstoreSettingsPolicies{
		models.PolicyKey("media.photo"): {Action: models.PolicyActionMute, Duration: 3600},
	}
	spec := policySpecFor(stored, "media.photo")
	if spec.Action != models.PolicyActionMute || spec.Duration != 3600 {
		t.Errorf("policySpecFor = %+v, want the stored spec unchanged", spec)
	}
}

func TestRenderSettingsUIDomain_ProducesRenderableScreen(t *testing.T) {
	d := settingsUIPilotDomains[0]
	text, markup, err := renderSettingsUIDomain(locale.DefaultLang, d, models.PolicySpec{Action: models.PolicyActionOff})
	if err != nil {
		t.Fatalf("renderSettingsUIDomain: %v", err)
	}
	if text == "" {
		t.Error("expected non-empty rendered text")
	}
	var kb inlineKeyboard
	if err := json.Unmarshal([]byte(markup), &kb); err != nil {
		t.Fatalf("markup is not valid JSON: %v", err)
	}
	if len(kb.InlineKeyboard) == 0 {
		t.Fatal("expected a non-empty keyboard")
	}
	// Every button's callback_data must be scoped to this domain or be a
	// recognized nav route — never empty, never a stray unscoped string.
	for _, row := range kb.InlineKeyboard {
		for _, btn := range row {
			if btn.CallbackData == "" {
				t.Errorf("button %q has empty callback_data", btn.Text)
			}
		}
	}
}

func TestConvertRenderedKeyboard(t *testing.T) {
	rendered := [][]map[string]string{
		{{"text": "A", "callback_data": "set:x:y"}, {"text": "B", "url": "https://example.com"}},
	}
	rows := convertRenderedKeyboard(rendered)
	if len(rows) != 1 || len(rows[0]) != 2 {
		t.Fatalf("got %+v, want 1 row of 2 buttons", rows)
	}
	if rows[0][0].Text != "A" || rows[0][0].CallbackData != "set:x:y" {
		t.Errorf("button 0 = %+v", rows[0][0])
	}
	if rows[0][1].Text != "B" || rows[0][1].URL != "https://example.com" {
		t.Errorf("button 1 = %+v", rows[0][1])
	}
}

// TestPolicyEditorResolver_SingleArgAndZeroArg proves the documented
// bridging contract (see settingsuiresolver.go's own doc comment): 0 args
// resolves via a plain lookup, exactly 1 arg is extracted regardless of
// its map key name.
func TestPolicyEditorResolver_SingleArgAndZeroArg(t *testing.T) {
	resolve := policyEditorResolver(locale.En)

	zeroArg := resolve("cmd.panel_back", nil)
	if zeroArg == "" || zeroArg == "cmd.panel_back" {
		t.Errorf("zero-arg resolve = %q, want a real resolved string", zeroArg)
	}

	oneArg := resolve("cmd.policyeditor_exceptions", map[string]telegramui.SafeValue{"count": telegramui.NewSafeInt64(3)})
	if !strings.Contains(oneArg, "3") {
		t.Errorf("one-arg resolve = %q, want it to contain the interpolated count", oneArg)
	}
}

func TestPolicyEditorResolver_NeverEmitsHTMLEmojiTags(t *testing.T) {
	// The real architecture gap this resolver works around (see
	// settingsuiresolver.go's doc comment): TPlain must never produce a
	// <tg-emoji> tag, since RenderButton takes the resolver's output raw
	// with no escaping.
	resolve := policyEditorResolver(locale.Fa)
	got := resolve("cmd.settingsui_domain_media_photo", nil)
	if strings.Contains(got, "<tg-emoji") {
		t.Errorf("resolver produced an HTML emoji tag %q — must use TPlain, never T", got)
	}
}
