package telegramui

import "testing"

func validButton(t *testing.T) ButtonSpec {
	t.Helper()
	cb, err := NewCallbackRef("pnl:home")
	if err != nil {
		t.Fatalf("NewCallbackRef: %v", err)
	}
	return ButtonSpec{
		LabelKey: "panel.home",
		Intent:   IntentPrimary,
		Action:   ButtonAction{Callback: &cb},
	}
}

func TestValidateButton_ValidButtonHasNoErrors(t *testing.T) {
	if errs := ValidateButton(validButton(t)); len(errs) != 0 {
		t.Errorf("unexpected errors: %v", errs)
	}
}

func TestValidateButton_NoActionSetIsError(t *testing.T) {
	b := validButton(t)
	b.Action = ButtonAction{}
	errs := ValidateButton(b)
	if len(errs) == 0 {
		t.Fatal("expected an error for a button with no action set")
	}
}

func TestValidateButton_MoreThanOneActionIsError(t *testing.T) {
	b := validButton(t)
	u, err := NewSafeURL("https://example.com")
	if err != nil {
		t.Fatalf("NewSafeURL: %v", err)
	}
	b.Action.URL = &u // now both Callback and URL are set
	errs := ValidateButton(b)
	if len(errs) == 0 {
		t.Fatal("expected an error for a button with two actions set")
	}
}

func TestValidateButton_EmptyLabelKeyIsError(t *testing.T) {
	b := validButton(t)
	b.LabelKey = ""
	errs := ValidateButton(b)
	if len(errs) == 0 {
		t.Fatal("expected an error for an empty LabelKey")
	}
}

func TestValidateButton_UnknownIntentIsError(t *testing.T) {
	b := validButton(t)
	b.Intent = ButtonIntent("not_a_real_intent")
	errs := ValidateButton(b)
	if len(errs) == 0 {
		t.Fatal("expected an error for an unrecognized intent")
	}
}

func TestValidateButton_CollectsMultipleErrorsInOnePass(t *testing.T) {
	b := ButtonSpec{} // no action, no label, no intent
	errs := ValidateButton(b)
	if len(errs) < 3 {
		t.Fatalf("expected at least 3 collected errors, got %d: %v", len(errs), errs)
	}
}

func TestValidateKeyboard_AggregatesAcrossRows(t *testing.T) {
	good := validButton(t)
	bad := ButtonSpec{} // triggers 3 errors

	kb := KeyboardSpec{Rows: [][]ButtonSpec{{good}, {bad}}}
	errs := ValidateKeyboard(kb)
	if len(errs) < 3 {
		t.Fatalf("expected the bad button's errors to be aggregated, got %d errors: %v", len(errs), errs)
	}
}

func TestValidateKeyboard_AllValidHasNoErrors(t *testing.T) {
	good1 := validButton(t)
	good2 := validButton(t)
	kb := KeyboardSpec{Rows: [][]ButtonSpec{{good1, good2}}}
	if errs := ValidateKeyboard(kb); len(errs) != 0 {
		t.Errorf("unexpected errors: %v", errs)
	}
}
