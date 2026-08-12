package telegramui

import "fmt"

// ValidateButton enforces plan 013 §6.1's stated rules: exactly one
// Action field set, a non-empty LabelKey, a recognized Intent. A
// callback's byte length is already guaranteed by CallbackRef's own
// constructor (safevalues.go) — nothing to re-check here. Collects every
// problem in one pass, matching this project's established
// shared/ruledsl.Validate / shared/adaptivepool.Policy.Validate
// precedent, rather than stopping at the first issue.
func ValidateButton(b ButtonSpec) []error {
	var errs []error
	switch n := b.Action.setCount(); {
	case n == 0:
		errs = append(errs, fmt.Errorf("telegramui: button %q has no action set", b.LabelKey))
	case n > 1:
		errs = append(errs, fmt.Errorf("telegramui: button %q has %d actions set, want exactly 1", b.LabelKey, n))
	}
	if b.LabelKey == "" {
		errs = append(errs, fmt.Errorf("telegramui: button has an empty LabelKey"))
	}
	if !knownIntents[b.Intent] {
		errs = append(errs, fmt.Errorf("telegramui: button %q has unrecognized intent %q", b.LabelKey, b.Intent))
	}
	return errs
}

// ValidateKeyboard runs ValidateButton over every button in every row and
// collects all resulting errors.
func ValidateKeyboard(k KeyboardSpec) []error {
	var errs []error
	for _, row := range k.Rows {
		for _, b := range row {
			errs = append(errs, ValidateButton(b)...)
		}
	}
	return errs
}
