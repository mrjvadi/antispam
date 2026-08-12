package telegramui

// ButtonIntent is plan 013 §6.1's exact intent enum — semantic, not a
// color choice a caller picks directly (§6.2: "رنگ را برای decoration
// استفاده نکن").
type ButtonIntent string

const (
	IntentPrimary     ButtonIntent = "primary"
	IntentPositive    ButtonIntent = "positive"
	IntentDestructive ButtonIntent = "destructive"
	IntentNeutral     ButtonIntent = "neutral"
	IntentNavigation  ButtonIntent = "navigation"
)

var knownIntents = map[ButtonIntent]bool{
	IntentPrimary: true, IntentPositive: true, IntentDestructive: true,
	IntentNeutral: true, IntentNavigation: true,
}

// IntentToStyle maps a ButtonIntent onto Telegram's inline-button style
// keyword — plan 013 §6.2's table. ok=false for an unrecognized intent
// (fail closed, don't guess a style).
func IntentToStyle(i ButtonIntent) (style string, ok bool) {
	switch i {
	case IntentPrimary:
		return "primary", true
	case IntentPositive:
		return "success", true
	case IntentDestructive:
		return "danger", true
	case IntentNeutral, IntentNavigation:
		return "unset", true // §6.2: navigation is only ever primary for a standout CTA, handled by the caller choosing IntentPrimary directly, not a separate style here
	default:
		return "", false
	}
}

// ButtonAction is plan 013 §6.1's action union — exactly one field should
// be set (enforced by ValidateButton, not the type itself, since Go has
// no compile-time tagged-union enforcement for structs).
type ButtonAction struct {
	Callback *CallbackRef
	URL      *SafeURL
	CopyText *SafeCopyText
	WebApp   *SafeWebApp
}

// setCount returns how many of ButtonAction's four fields are non-nil —
// the core input to ValidateButton's "exactly one action" rule.
func (a ButtonAction) setCount() int {
	n := 0
	if a.Callback != nil {
		n++
	}
	if a.URL != nil {
		n++
	}
	if a.CopyText != nil {
		n++
	}
	if a.WebApp != nil {
		n++
	}
	return n
}

// ButtonSpec is plan 013 §6.1's typed button — field-for-field from the
// plan's own Go sketch. LabelKey is a shared/locale catalog key (Plan 013
// Phase C's job to resolve — not resolved here), Args are the named
// arguments SafeFormat-style interpolation into that key's template would
// use, every value already one of this package's SafeValue types.
type ButtonSpec struct {
	LabelKey    string
	Args        map[string]SafeValue
	Intent      ButtonIntent
	Icon        string // logical asset name, never a raw custom emoji ID (plan 013 §6.2)
	Action      ButtonAction
	A11yHintKey string
}
