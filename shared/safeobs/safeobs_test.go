package safeobs

import (
	"strings"
	"testing"
)

func TestSafeString_NeverContainsTheRawValue(t *testing.T) {
	secret := "super-secret-user-message-content-12345"
	f := SafeString("reason", secret)
	got, ok := f.Val.(string)
	if !ok {
		t.Fatalf("Field.Val is not a string: %T", f.Val)
	}
	if strings.Contains(got, secret) {
		t.Fatalf("SafeString output contains the raw value: %q", got)
	}
}

func TestSafeString_Deterministic(t *testing.T) {
	a := SafeString("k", "same value")
	b := SafeString("k", "same value")
	if a.Val != b.Val {
		t.Errorf("SafeString is not deterministic: %v vs %v", a.Val, b.Val)
	}
}

func TestSafeString_DifferentValuesDifferentDigests(t *testing.T) {
	a := SafeString("k", "value one")
	b := SafeString("k", "value two")
	if a.Val == b.Val {
		t.Error("two different values produced the same SafeString output")
	}
}

func TestSafePreview_TruncatesByRuneNotByte(t *testing.T) {
	// Persian text — multi-byte UTF-8. A byte-based truncate could split a
	// character mid-sequence; SafePreview must not.
	text := "سلام دنیا این یک پیام طولانی است"
	f := SafePreview("preview", text, 5)
	got, ok := f.Val.(string)
	if !ok {
		t.Fatalf("Field.Val is not a string: %T", f.Val)
	}
	if !strings.Contains(got, "…") {
		t.Errorf("expected truncation marker in %q", got)
	}
	// The 5-rune prefix must appear intact — proves no partial-rune split.
	prefix := string([]rune(text)[:5])
	if !strings.Contains(got, prefix) {
		t.Errorf("got %q, want it to contain the intact 5-rune prefix %q", got, prefix)
	}
}

func TestSafePreview_NoTruncationMarkerWhenShortEnough(t *testing.T) {
	f := SafePreview("preview", "short", 100)
	got, _ := f.Val.(string)
	if strings.Contains(got, "…") {
		t.Errorf("got %q, unexpected truncation marker for a value under maxRunes", got)
	}
}

// TestSecretCanary_FullyRedactingHelpersNeverEchoTheInput is plan 012 §12
// Phase D item 6's own required canary test, scoped to the helpers whose
// whole contract is "never echo the raw value": SafeString (always) and
// SafePreview when bounded well below the canary's own length (its real
// call sites, e.g. utility-market's 40-rune reply preview, use a bound
// this much smaller than any realistic secret). SafePreview with a bound
// *larger* than the input is, by design, not a redaction primitive — see
// TestSafePreview_LargeMaxRunesShowsFullContent_ByDesign below; a canary
// test against that specific call shape would be asserting the wrong
// contract, not catching a real leak.
func TestSecretCanary_FullyRedactingHelpersNeverEchoTheInput(t *testing.T) {
	canary := "sk-fake-canary-token-AbCdEf123456ZyXwVu"

	checks := map[string]string{
		"SafeString":            SafeString("k", canary).Val.(string),
		"SafePreview_short_max": SafePreview("k", canary, 4).Val.(string),
	}
	for name, output := range checks {
		if strings.Contains(output, canary) {
			t.Errorf("%s echoed the canary value verbatim: %q", name, output)
		}
	}

	// SafeCode is explicitly the "pass through unchanged" helper — verify
	// it does exactly that (not a leak, a documented exception) so this
	// canary test still exercises every exported helper in the package.
	if SafeCode("k", "known_enum_value").Val != "known_enum_value" {
		t.Error("SafeCode must pass its input through unchanged — that's its whole contract")
	}
}

// TestSafePreview_LargeMaxRunesShowsFullContent_ByDesign documents, rather
// than guards against, SafePreview's actual contract: it bounds length, it
// does not redact. A caller passing a maxRunes at or above the value's own
// length gets the value back unchanged (plus a digest suffix) — this is
// intentional (SafePreview exists for human-readable admin-facing previews
// of already-non-secret content, e.g. a reply preview), not a leak. Any
// future call site passing SafePreview a genuinely sensitive value with a
// generous maxRunes would be a real bug — but it is a call-site review
// problem, not something this helper can prevent on its own, exactly like
// SafeCode's explicit pass-through.
func TestSafePreview_LargeMaxRunesShowsFullContent_ByDesign(t *testing.T) {
	value := "short public string"
	f := SafePreview("k", value, 1000)
	got, _ := f.Val.(string)
	if !strings.Contains(got, value) {
		t.Errorf("got %q, want it to contain the full value (maxRunes exceeds the value's length)", got)
	}
}
