package inputguard

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// zwnj is U+200C, Zero Width Non-Joiner — a legitimate, meaning-bearing
// character in Persian/Arabic script (it distinguishes, e.g., a verb form
// from a compound word) that must never be blindly stripped or flagged
// just for existing (plan 012 §6.1: valid ZWNJ must not be removed
// blindly). Every *other* zero-width character is still flagged. Written
// as a \u escape, not a literal invisible character, so this source file
// never carries content a diff/editor/terminal could silently mangle —
// same reasoning applies to every rune literal below.
const zwnj = '\u200c'

// combiningDensityThreshold flags a run of runes as excessively
// combining-mark-heavy (a classic Zalgo/obfuscation pattern) once more
// than this fraction of runes in the text are combining marks. A plain
// baseline, not tuned against a real corpus yet — plan 012 §6.1 itself
// expects this package's numbers to be revisited once one exists.
const combiningDensityThreshold = 0.3

// Text is a validated field value. It deliberately has no Stringer,
// MarshalJSON, or MarshalText — plan 012 §6.1's explicit safety
// requirement so a stray logger.Any(text) or an incidental JSON
// encode can never leak raw content through a generic code path; every
// caller must go through one of this type's named, purpose-specific
// accessors instead.
type Text struct {
	original  string
	canonical string
	flags     []RiskFlag
}

// AnalysisText is the original (not canonicalized) value, bounded by
// ValidateText's own truncation — this is the view a Rule Engine/security
// scanner should analyze; it must never be double-canonicalized on top of
// whatever ValidateText already decided.
func (t Text) AnalysisText() string { return t.original }

// CanonicalText is the NFC-normalized, Unicode-folded view meant for
// detection/matching (e.g. duplicate/fingerprint comparison) — kept
// strictly separate from AnalysisText so evidence/display never silently
// shows the folded form instead of what the user actually sent.
func (t Text) CanonicalText() string { return t.canonical }

func (t Text) ByteLen() int { return len(t.original) }
func (t Text) RuneLen() int { return utf8.RuneCountInString(t.original) }

// Flags returns a copy — callers must not be able to mutate the Text's
// own internal slice through the returned value.
func (t Text) Flags() []RiskFlag {
	out := make([]RiskFlag, len(t.flags))
	copy(out, t.flags)
	return out
}

// HasFlag is a convenience check callers reach for constantly.
func (t Text) HasFlag(f RiskFlag) bool {
	for _, existing := range t.flags {
		if existing == f {
			return true
		}
	}
	return false
}

// Fingerprint returns an HMAC-SHA256 digest of the canonical text, hex
// encoded — never a plain SHA-256, which would make a short string
// dictionary-guessable (plan 012 §6.1's explicit requirement). key should
// be a rotating, non-exported secret; the caller is responsible for
// recording which key version produced a given digest alongside it, since
// that pairing is what makes correlation across a key rotation possible —
// this method only ever sees one key at a time.
func (t Text) Fingerprint(key []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(t.canonical))
	return hex.EncodeToString(mac.Sum(nil))
}

// ValidateText validates and canonicalizes raw for kind. Invalid UTF-8 is
// rejected (flagged, not silently replaced — an automatic U+FFFD
// substitution would change what evidence downstream ends up seeing,
// plan 012 §6.1's explicit rule), and the value is truncated (never
// silently, always producing an over_length Violation) to kind's policy
// bounds before any further analysis runs, so a pathological input can't
// make canonicalization or flag-scanning itself expensive.
func ValidateText(kind FieldKind, raw string) (Text, []Violation) {
	var violations []Violation
	pol := policyFor(kind)

	valid := utf8.ValidString(raw)
	if !valid {
		violations = append(violations, Violation{Field: kind, Code: string(FlagInvalidUTF8)})
	}

	truncated := raw
	if len(truncated) > pol.maxBytes {
		truncated = truncated[:pol.maxBytes]
		violations = append(violations, Violation{Field: kind, Code: string(FlagOverLength), Limit: pol.maxBytes, Actual: len(raw)})
	} else if n := utf8.RuneCountInString(truncated); valid && n > pol.maxRunes {
		violations = append(violations, Violation{Field: kind, Code: string(FlagOverLength), Limit: pol.maxRunes, Actual: n})
	}

	flags := scanFlags(truncated, valid)
	if !valid {
		flags = append([]RiskFlag{FlagInvalidUTF8}, flags...)
	}

	canonical := truncated
	if valid {
		canonical = norm.NFC.String(truncated)
	}

	return Text{original: truncated, canonical: canonical, flags: dedupFlags(flags)}, violations
}

// scanFlags walks runes once, classifying each — bidi override/isolate
// controls, C0/C1 control characters, NUL, non-ZWNJ zero-width
// characters, and combining-mark density (plan 012 §6.1's exact list).
// Skips scanning entirely for invalid UTF-8 (utf8.DecodeRuneInString
// already has well-defined RuneError behavior there, but a per-rune
// semantic judgement on already-known-broken input isn't meaningful).
func scanFlags(s string, validUTF8 bool) []RiskFlag {
	if !validUTF8 {
		return nil
	}
	var flags []RiskFlag
	combining := 0
	total := 0
	for _, r := range s {
		total++
		switch {
		case r == 0:
			flags = append(flags, FlagControlChar)
		case r < 0x20 && r != '\n' && r != '\t':
			flags = append(flags, FlagControlChar)
		case r >= 0x7f && r <= 0x9f:
			flags = append(flags, FlagControlChar)
		case isBidiControl(r):
			flags = append(flags, FlagBidiControl)
		case isZeroWidth(r) && r != zwnj:
			flags = append(flags, FlagZeroWidth)
		}
		if isCombiningMark(r) {
			combining++
		}
	}
	if total > 0 && float64(combining)/float64(total) > combiningDensityThreshold {
		flags = append(flags, FlagExcessCombining)
	}
	return flags
}

// isBidiControl covers the explicit-directional-formatting and isolate
// control characters — LRE U+202A, RLE U+202B, PDF U+202C, LRO U+202D,
// RLO U+202E, plus the newer isolate block LRI U+2066, RLI U+2067,
// FSI U+2068, PDI U+2069. These can visually reorder surrounding text and
// are a known spoofing vector, never legitimate in ordinary user content.
func isBidiControl(r rune) bool {
	switch r {
	case '\u202a', '\u202b', '\u202c', '\u202d', '\u202e',
		'\u2066', '\u2067', '\u2068', '\u2069':
		return true
	}
	return false
}

// isZeroWidth covers the common zero-width characters other than ZWNJ
// (which has its own carve-out above): ZWSP U+200B, ZWJ U+200D, word
// joiner U+2060, and the zero-width no-break space / BOM U+FEFF.
func isZeroWidth(r rune) bool {
	switch r {
	case '\u200b', '\u200d', '\u2060', '\ufeff':
		return true
	}
	return false
}

// isCombiningMark is a pragmatic range check (combining diacritical marks
// and their extended/supplement blocks) rather than a full Unicode
// category table — sufficient for density-based Zalgo detection without
// pulling in a full category database for this pass.
func isCombiningMark(r rune) bool {
	switch {
	case r >= 0x0300 && r <= 0x036f: // Combining Diacritical Marks
		return true
	case r >= 0x1ab0 && r <= 0x1aff: // Combining Diacritical Marks Extended
		return true
	case r >= 0x1dc0 && r <= 0x1dff: // Combining Diacritical Marks Supplement
		return true
	case r >= 0x20d0 && r <= 0x20ff: // Combining Diacritical Marks for Symbols
		return true
	}
	return false
}

func dedupFlags(flags []RiskFlag) []RiskFlag {
	if len(flags) < 2 {
		return flags
	}
	seen := make(map[RiskFlag]bool, len(flags))
	out := make([]RiskFlag, 0, len(flags))
	for _, f := range flags {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}
