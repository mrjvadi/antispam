package inputguard

import (
	"strings"
	"testing"
)

func TestValidateText_PersianZWNJPreserved(t *testing.T) {
	// "می‌شود" uses a real ZWNJ (U+200C) between the prefix and stem —
	// stripping or flagging it would be a real regression for Persian text.
	raw := "این پیام می" + string(rune(zwnj)) + "شود"
	text, violations := ValidateText(FieldMessageText, raw)
	if len(violations) != 0 {
		t.Fatalf("unexpected violations: %+v", violations)
	}
	if text.HasFlag(FlagZeroWidth) {
		t.Error("a valid ZWNJ must never be flagged as zero_width")
	}
	if text.AnalysisText() != raw {
		t.Errorf("AnalysisText must preserve ZWNJ verbatim: got %q, want %q", text.AnalysisText(), raw)
	}
}

func TestValidateText_OtherZeroWidthFlagged(t *testing.T) {
	raw := "hello" + string(rune(0x200B)) + "world" // ZWSP, not ZWNJ
	text, _ := ValidateText(FieldMessageText, raw)
	if !text.HasFlag(FlagZeroWidth) {
		t.Error("a non-ZWNJ zero-width character must be flagged")
	}
}

func TestValidateText_BidiControlFlagged(t *testing.T) {
	raw := "safe" + string(rune(0x202E)) + "text" // RLO
	text, _ := ValidateText(FieldName, raw)
	if !text.HasFlag(FlagBidiControl) {
		t.Error("RLO must be flagged as bidi_control")
	}
}

func TestValidateText_ControlCharFlagged(t *testing.T) {
	raw := "abc\x00def"
	text, _ := ValidateText(FieldMessageText, raw)
	if !text.HasFlag(FlagControlChar) {
		t.Error("embedded NUL must be flagged as control_char")
	}
}

func TestValidateText_InvalidUTF8Rejected(t *testing.T) {
	raw := "valid" + string([]byte{0xff, 0xfe}) + "invalid"
	text, violations := ValidateText(FieldMessageText, raw)
	if !text.HasFlag(FlagInvalidUTF8) {
		t.Error("invalid UTF-8 must be flagged")
	}
	found := false
	for _, v := range violations {
		if v.Code == string(FlagInvalidUTF8) {
			found = true
		}
	}
	if !found {
		t.Error("invalid UTF-8 must produce a Violation, not just a flag")
	}
	// The original bytes must be preserved verbatim — no silent U+FFFD
	// substitution that would alter evidence (plan 012 §6.1).
	if text.AnalysisText() != raw {
		t.Error("invalid UTF-8 input must not be silently rewritten")
	}
}

func TestValidateText_ExcessCombiningFlagged(t *testing.T) {
	var b strings.Builder
	b.WriteString("z")
	for i := 0; i < 20; i++ {
		b.WriteRune(0x0301) // combining acute accent, repeated = Zalgo-style
	}
	text, _ := ValidateText(FieldMessageText, b.String())
	if !text.HasFlag(FlagExcessCombining) {
		t.Error("a Zalgo-style combining-mark run must be flagged")
	}
}

func TestValidateText_OverLength(t *testing.T) {
	raw := strings.Repeat("a", 1000)
	_, violations := ValidateText(FieldUsername, raw) // username cap is much smaller
	if len(violations) == 0 {
		t.Fatal("expected an over_length violation for a username this long")
	}
	found := false
	for _, v := range violations {
		if v.Code == string(FlagOverLength) {
			found = true
			if v.Actual != len(raw) {
				t.Errorf("Actual = %d, want %d", v.Actual, len(raw))
			}
		}
	}
	if !found {
		t.Error("expected an over_length violation code")
	}
}

func TestValidateText_UnregisteredFieldKindFailsClosed(t *testing.T) {
	raw := strings.Repeat("a", 2000)
	_, violations := ValidateText(FieldKind("totally_unknown"), raw)
	if len(violations) == 0 {
		t.Error("an unregistered FieldKind must still enforce a conservative default limit, not accept unbounded input")
	}
}

func TestText_NoStringerOrMarshal(t *testing.T) {
	// Compile-time-flavored check: Text must not satisfy fmt.Stringer,
	// json.Marshaler, or encoding.TextMarshaler — a stray logger.Any(text)
	// or json.Marshal(text) must never leak raw content. This is checked
	// via type assertion at runtime since Go has no direct "does not
	// implement" compile check.
	text, _ := ValidateText(FieldMessageText, "hello")
	var v any = text
	if _, ok := v.(interface{ String() string }); ok {
		t.Error("Text must not implement fmt.Stringer")
	}
	if _, ok := v.(interface{ MarshalJSON() ([]byte, error) }); ok {
		t.Error("Text must not implement json.Marshaler")
	}
	if _, ok := v.(interface{ MarshalText() ([]byte, error) }); ok {
		t.Error("Text must not implement encoding.TextMarshaler")
	}
}

func TestText_Fingerprint(t *testing.T) {
	key1 := []byte("key-v1-secret")
	key2 := []byte("key-v2-secret")

	a, _ := ValidateText(FieldMessageText, "hello world")
	b, _ := ValidateText(FieldMessageText, "hello world")
	c, _ := ValidateText(FieldMessageText, "different text")

	if a.Fingerprint(key1) != b.Fingerprint(key1) {
		t.Error("same canonical text + same key must produce the same fingerprint")
	}
	if a.Fingerprint(key1) == c.Fingerprint(key1) {
		t.Error("different text must produce a different fingerprint")
	}
	if a.Fingerprint(key1) == a.Fingerprint(key2) {
		t.Error("a key rotation must change the fingerprint (HMAC, not a bare hash)")
	}
	// 64 hex chars = 32 bytes = SHA-256 output size.
	if len(a.Fingerprint(key1)) != 64 {
		t.Errorf("fingerprint length = %d, want 64 (hex-encoded SHA-256)", len(a.Fingerprint(key1)))
	}
}

func TestValidateText_CanonicalDistinctFromAnalysis(t *testing.T) {
	// NFC-composes "e" + combining acute into the single precomposed
	// character — CanonicalText should differ from AnalysisText here,
	// proving the two views are actually independent.
	raw := "é"
	text, _ := ValidateText(FieldMessageText, raw)
	if text.AnalysisText() != raw {
		t.Error("AnalysisText must stay exactly as typed")
	}
	if text.CanonicalText() == text.AnalysisText() {
		t.Error("CanonicalText should differ from AnalysisText for a decomposed sequence with an NFC precomposed form")
	}
}
