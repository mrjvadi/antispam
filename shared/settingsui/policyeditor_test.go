package settingsui

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/telegramui"
)

func basicInput() PolicyEditorInput {
	return PolicyEditorInput{
		CallbackDomain:   "link",
		StatusHeaderKey:  "cmd.policyeditor_status_link",
		StatusHeaderArgs: nil,
		Spec:             models.PolicySpec{Enabled: true, Action: models.PolicyActionDeleteOnly, Duration: 1800, Delete: true},
		AvailableActions: []models.PolicyAction{models.PolicyActionOff, models.PolicyActionWarn, models.PolicyActionDeleteOnly, models.PolicyActionMute},
		ActionLabelKeys: map[models.PolicyAction]string{
			models.PolicyActionOff:        "cmd.policyeditor_action_off",
			models.PolicyActionWarn:       "cmd.policyeditor_action_warn",
			models.PolicyActionDeleteOnly: "cmd.policyeditor_action_delete",
			models.PolicyActionMute:       "cmd.policyeditor_action_mute",
		},
		DurationPresets: []DurationPreset{
			{LabelKey: "cmd.policyeditor_dur_1h", Seconds: 3600},
			{LabelKey: "cmd.policyeditor_dur_30m", Seconds: 1800},
			{LabelKey: "cmd.policyeditor_dur_forever", Seconds: 0},
		},
		ExceptionCount: 2,
	}
}

func allButtons(t *testing.T, screen telegramui.ScreenSpec) []telegramui.ButtonSpec {
	t.Helper()
	if screen.Keyboard == nil {
		t.Fatal("expected a non-nil keyboard")
	}
	var out []telegramui.ButtonSpec
	for _, row := range screen.Keyboard.Rows {
		out = append(out, row...)
	}
	return out
}

func TestBuildPolicyEditorScreen_RequiresCallbackDomain(t *testing.T) {
	in := basicInput()
	in.CallbackDomain = ""
	if _, err := BuildPolicyEditorScreen(in); err == nil {
		t.Error("want an error for empty CallbackDomain")
	}
}

func TestBuildPolicyEditorScreen_RequiresStatusHeaderKey(t *testing.T) {
	in := basicInput()
	in.StatusHeaderKey = ""
	if _, err := BuildPolicyEditorScreen(in); err == nil {
		t.Error("want an error for empty StatusHeaderKey")
	}
}

func TestBuildPolicyEditorScreen_RequiresAvailableActions(t *testing.T) {
	in := basicInput()
	in.AvailableActions = nil
	if _, err := BuildPolicyEditorScreen(in); err == nil {
		t.Error("want an error for empty AvailableActions")
	}
}

func TestBuildPolicyEditorScreen_MissingActionLabelKeyErrors(t *testing.T) {
	in := basicInput()
	delete(in.ActionLabelKeys, models.PolicyActionMute)
	if _, err := BuildPolicyEditorScreen(in); err == nil {
		t.Error("want an error when an AvailableActions entry has no matching ActionLabelKeys entry")
	}
}

func TestBuildPolicyEditorScreen_StatusHeaderIsFirstBodyNode(t *testing.T) {
	in := basicInput()
	screen, err := BuildPolicyEditorScreen(in)
	if err != nil {
		t.Fatalf("BuildPolicyEditorScreen: %v", err)
	}
	if screen.TitleKey != in.StatusHeaderKey {
		t.Errorf("TitleKey = %q, want %q", screen.TitleKey, in.StatusHeaderKey)
	}
	if len(screen.BodyNodes) != 1 || screen.BodyNodes[0].Text == nil || screen.BodyNodes[0].Text.Key != in.StatusHeaderKey {
		t.Errorf("BodyNodes = %+v, want a single Text node with the status header key", screen.BodyNodes)
	}
}

func TestBuildPolicyEditorScreen_CurrentActionIsHighlighted(t *testing.T) {
	in := basicInput()
	screen, err := BuildPolicyEditorScreen(in)
	if err != nil {
		t.Fatalf("BuildPolicyEditorScreen: %v", err)
	}
	for _, b := range allButtons(t, screen) {
		if b.LabelKey == in.ActionLabelKeys[models.PolicyActionDeleteOnly] {
			if b.Intent != telegramui.IntentPrimary {
				t.Errorf("current action button intent = %q, want IntentPrimary", b.Intent)
			}
		}
		if b.LabelKey == in.ActionLabelKeys[models.PolicyActionWarn] {
			if b.Intent != telegramui.IntentNeutral {
				t.Errorf("non-current action button intent = %q, want IntentNeutral", b.Intent)
			}
		}
	}
}

func TestBuildPolicyEditorScreen_CurrentDurationIsHighlighted(t *testing.T) {
	in := basicInput()
	screen, err := BuildPolicyEditorScreen(in)
	if err != nil {
		t.Fatalf("BuildPolicyEditorScreen: %v", err)
	}
	for _, b := range allButtons(t, screen) {
		switch b.LabelKey {
		case "cmd.policyeditor_dur_30m": // matches Spec.Duration=1800
			if b.Intent != telegramui.IntentPrimary {
				t.Errorf("current duration button intent = %q, want IntentPrimary", b.Intent)
			}
		case "cmd.policyeditor_dur_1h":
			if b.Intent != telegramui.IntentNeutral {
				t.Errorf("non-current duration button intent = %q, want IntentNeutral", b.Intent)
			}
		}
	}
}

func TestBuildPolicyEditorScreen_EmptyDurationPresetsOmitsRow(t *testing.T) {
	in := basicInput()
	in.DurationPresets = nil
	screen, err := BuildPolicyEditorScreen(in)
	if err != nil {
		t.Fatalf("BuildPolicyEditorScreen: %v", err)
	}
	for _, b := range allButtons(t, screen) {
		if strings.HasPrefix(b.LabelKey, "cmd.policyeditor_dur_") {
			t.Errorf("found a duration button %q with no DurationPresets supplied", b.LabelKey)
		}
	}
}

func TestBuildPolicyEditorScreen_ToggleIntentsReflectSpec(t *testing.T) {
	in := basicInput() // Delete: true, Notify: false (zero value)
	screen, err := BuildPolicyEditorScreen(in)
	if err != nil {
		t.Fatalf("BuildPolicyEditorScreen: %v", err)
	}
	for _, b := range allButtons(t, screen) {
		switch b.LabelKey {
		case keyToggleDelete:
			if b.Intent != telegramui.IntentPositive {
				t.Errorf("delete toggle intent = %q, want IntentPositive (Spec.Delete=true)", b.Intent)
			}
		case keyToggleNotify:
			if b.Intent != telegramui.IntentNeutral {
				t.Errorf("notify toggle intent = %q, want IntentNeutral (Spec.Notify=false)", b.Intent)
			}
		}
	}
}

func TestBuildPolicyEditorScreen_ExceptionsButtonCarriesCount(t *testing.T) {
	in := basicInput()
	screen, err := BuildPolicyEditorScreen(in)
	if err != nil {
		t.Fatalf("BuildPolicyEditorScreen: %v", err)
	}
	found := false
	for _, b := range allButtons(t, screen) {
		if b.LabelKey == keyExceptions {
			found = true
			count, ok := b.Args["count"].(telegramui.SafeInt64)
			if !ok || count.Int64() != int64(in.ExceptionCount) {
				t.Errorf("exceptions button count arg = %+v, want SafeInt64(%d)", b.Args["count"], in.ExceptionCount)
			}
		}
	}
	if !found {
		t.Error("exceptions button not found")
	}
}

func TestBuildPolicyEditorScreen_NavigationRowIsFixedAndLast(t *testing.T) {
	in := basicInput()
	screen, err := BuildPolicyEditorScreen(in)
	if err != nil {
		t.Fatalf("BuildPolicyEditorScreen: %v", err)
	}
	rows := screen.Keyboard.Rows
	last := rows[len(rows)-1]
	if len(last) != 3 {
		t.Fatalf("last row has %d buttons, want 3 (back/home/help)", len(last))
	}
	wantKeys := []string{keyNavBack, keyNavHome, keyNavHelp}
	for i, b := range last {
		if b.LabelKey != wantKeys[i] {
			t.Errorf("nav button %d = %q, want %q", i, b.LabelKey, wantKeys[i])
		}
		if b.Intent != telegramui.IntentNavigation {
			t.Errorf("nav button %q intent = %q, want IntentNavigation", b.LabelKey, b.Intent)
		}
	}
}

func TestBuildPolicyEditorScreen_CallbackDataIsWellFormedAndDomainScoped(t *testing.T) {
	in := basicInput()
	screen, err := BuildPolicyEditorScreen(in)
	if err != nil {
		t.Fatalf("BuildPolicyEditorScreen: %v", err)
	}
	for _, b := range allButtons(t, screen) {
		if b.Action.Callback == nil {
			t.Errorf("button %q has no callback", b.LabelKey)
			continue
		}
		data := b.Action.Callback.String()
		if !strings.HasPrefix(data, "set:link:") {
			t.Errorf("callback_data %q does not start with the expected domain prefix set:link:", data)
		}
	}
}

// TestBuildPolicyEditorScreen_LongDomainRejected proves callbackData's
// telegramui.NewCallbackRef validation actually fires — Telegram's
// 64-byte callback_data limit, surfaced here rather than only discovered
// at send time.
func TestBuildPolicyEditorScreen_LongDomainRejected(t *testing.T) {
	in := basicInput()
	in.CallbackDomain = strings.Repeat("x", 100)
	if _, err := BuildPolicyEditorScreen(in); err == nil {
		t.Error("want an error when callback_data would exceed Telegram's 64-byte limit")
	}
}

// TestBuildPolicyEditorScreen_RendersThroughPlan013Pipeline is the real
// integration proof: this package's output is a genuine telegramui.ScreenSpec,
// consumable by plan 029's already-existing RenderScreen with no adapter —
// the whole point of building on top of Plan 013's typed UI system instead
// of a parallel one.
func TestBuildPolicyEditorScreen_RendersThroughPlan013Pipeline(t *testing.T) {
	in := basicInput()
	screen, err := BuildPolicyEditorScreen(in)
	if err != nil {
		t.Fatalf("BuildPolicyEditorScreen: %v", err)
	}
	resolve := func(key string, args map[string]telegramui.SafeValue) string { return key }
	body, keyboard, err := telegramui.RenderScreen(screen, resolve)
	if err != nil {
		t.Fatalf("RenderScreen: %v", err)
	}
	if body == "" {
		t.Error("rendered body is empty")
	}
	if len(keyboard) == 0 {
		t.Error("rendered keyboard has no rows")
	}
}
