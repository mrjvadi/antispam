// numberformat.go implements the "percent و decimal locale-aware باشند"
// part of plan 013 §8.5 — Persian output should use Extended Arabic-Indic
// digits and the Persian percent-sign convention, not raw Western digits
// with an English-style trailing "%".
package locale

import (
	"math"
	"strconv"
	"strings"
)

// persianDigits maps ASCII '0'-'9' to their Extended Arabic-Indic
// equivalents (U+06F0-U+06F9), the digit set Persian-locale Telegram
// clients render natively — distinct from the Arabic-Indic digits
// (U+0660-U+0669) some other RTL languages use.
var persianDigits = [10]rune{'۰', '۱', '۲', '۳', '۴', '۵', '۶', '۷', '۸', '۹'}

// ToLocaleDigits renders an ASCII-digit string (typically the output of
// strconv.Itoa/fmt's %d) in lang's native digit set. Only Fa has a
// distinct digit set among currently-shipped locales (see
// DefaultManifest); every other Lang, including En, passes s through
// unchanged since Western Arabic numerals are already its native set.
// Non-digit characters (a leading '-', a decimal separator) pass through
// unchanged in every case.
func ToLocaleDigits(lang Lang, s string) string {
	if lang != Fa {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(persianDigits[r-'0'])
		} else {
			b.WriteRune(r)
		}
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
