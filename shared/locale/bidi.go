// bidi.go implements plan 013 §8.5's bidi requirement: dynamic content
// (a username, a numeric ID — anything not part of a trusted template)
// embedded in RTL output must be wrapped in a generated bidi isolate, and
// user-provided bidi control characters must never reach output directly
// — only this package's own renderer may introduce one.
package locale

import "strings"

// Unicode bidi formatting characters relevant here, written as \u escapes
// (not literal invisible bytes) so they stay legible in source and diffs.
// FSI (first-strong isolate) is what IsolateBidi wraps content in, rather
// than LRI/RLI, because the wrapped content's own direction usually isn't
// known in advance (a username could be Latin- or Persian-shaped) — FSI
// derives it from the first strong-directional character inside the
// isolate instead of assuming one.
const (
	bidiLRM = "‎" // LEFT-TO-RIGHT MARK
	bidiRLM = "‏" // RIGHT-TO-LEFT MARK
	bidiALM = "؜" // ARABIC LETTER MARK
	bidiLRI = "⁦" // LEFT-TO-RIGHT ISOLATE
	bidiRLI = "⁧" // RIGHT-TO-LEFT ISOLATE
	bidiFSI = "⁨" // FIRST STRONG ISOLATE
	bidiPDI = "⁩" // POP DIRECTIONAL ISOLATE
	bidiLRE = "‪" // LEFT-TO-RIGHT EMBEDDING
	bidiRLE = "‫" // RIGHT-TO-LEFT EMBEDDING
	bidiPDF = "‬" // POP DIRECTIONAL FORMATTING
	bidiLRO = "‭" // LEFT-TO-RIGHT OVERRIDE
	bidiRLO = "‮" // RIGHT-TO-LEFT OVERRIDE
)

// bidiControlSet is every bidi formatting character StripBidiControls
// removes: the plain marks (LRM/RLM/ALM), the isolates, and the legacy
// embedding/override controls — the latter matter most to strip, since an
// override (LRO/RLO) left in user-supplied text could visually reorder
// trusted text around it, not just its own content, which isolation alone
// doesn't prevent.
const bidiControlSet = bidiLRM + bidiRLM + bidiALM +
	bidiLRI + bidiRLI + bidiFSI + bidiPDI +
	bidiLRE + bidiRLE + bidiPDF + bidiLRO + bidiRLO

// StripBidiControls removes every Unicode bidi formatting/isolate
// character from s. Call this on any user-provided string (a username, a
// note/filter's content, anything not authored as a trusted template)
// before it reaches output — directly, or implicitly via IsolateBidi,
// which always strips before wrapping.
func StripBidiControls(s string) string {
	if !strings.ContainsAny(s, bidiControlSet) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if strings.ContainsRune(bidiControlSet, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// IsolateBidi wraps dynamic content — a username, a numeric ID, any value
// not authored as part of a trusted template — in a first-strong bidi
// isolate, so it renders correctly regardless of the surrounding
// paragraph's direction. This matters most for Persian (RTL) templates
// embedding a Latin username or a plain numeric ID, and for English (LTR)
// templates embedding a Persian display name; without isolation, digits
// and mixed-direction runs can visually reorder in ways that make an ID
// or username misleading to read. s is always stripped of any
// user-supplied bidi controls first (see StripBidiControls) — the isolate
// this function introduces is the only one allowed to reach output.
func IsolateBidi(s string) string {
	return bidiFSI + StripBidiControls(s) + bidiPDI
}
