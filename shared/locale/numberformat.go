// numberformat.go implements the "percent و decimal locale-aware باشند"
// part of plan 013 §8.5 — Persian output should use Extended Arabic-Indic
// digits and the Persian percent-sign convention, not raw Western digits
// with an English-style trailing "%".
package locale

import (
	"math"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/enumwords"
)

// ToLocaleDigits renders an ASCII-digit string (typically the output of
// strconv.Itoa/fmt's %d) in lang's native digit set, via enumwords'
// "digit" catalog (config/locale/enums.yaml) rather than a hardcoded Go array
// — 2026-08-18, explicit user request ("1 تو فارسی میشه ۱"), same
// treatment as this file's own doc comment already called out: Persian's
// Extended Arabic-Indic digits (U+06F0-U+06F9) are a distinct set from
// the Arabic-Indic digits (U+0660-U+0669) some other RTL languages use —
// a future language with its own digit set registers it as new catalog
// entries, not a new Go array + branch here. A digit with no registered
// glyph for lang (every currently-shipped non-Fa locale) passes through
// unchanged, since Western Arabic numerals are that language's own
// native set. Non-digit characters (a leading '-', a decimal separator)
// always pass through unchanged.
func ToLocaleDigits(lang Lang, s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= '0' && r <= '9' {
			if glyph, ok := enumwords.DisplayWord("digit", string(lang), string(r)); ok {
				b.WriteString(glyph)
				continue
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

// FormatPercent renders a 0-1 ratio as a locale-appropriate percentage
// string, rounded to the nearest whole percent. Persian typography
// conventionally places the percent sign before the number (e.g. "٪۷۰"
// for 0.7), using U+066A ARABIC PERCENT SIGN rather than the ASCII '%' —
// verified against Persian orthography references, since core.telegram.org
// is DNS-filtered in this sandbox and can't be used for Bot-API-adjacent
// checks here anyway (this is a typography fact, not a Bot API one).
// English keeps the familiar trailing "%".
func FormatPercent(lang Lang, ratio float64) string {
	pct := int(math.Round(ratio * 100))
	digits := ToLocaleDigits(lang, strconv.Itoa(pct))
	if lang == Fa {
		return "٪" + digits
	}
	return digits + "%"
}
