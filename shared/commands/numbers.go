package commands

import (
	"strconv"
	"unicode"
)

// NormalizeDecimalDigits converts every Unicode decimal digit (category Nd)
// to ASCII while leaving all other text untouched. This covers Persian,
// Arabic-Indic, Urdu, Devanagari, Bengali, Thai, full-width, mathematical,
// and every other decimal script known to the Go Unicode tables.
func NormalizeDecimalDigits(value string) string {
	return string(runeMap(value, normalizeDecimalDigit))
}

func runeMap(value string, transform func(rune) rune) []rune {
	out := make([]rune, 0, len([]rune(value)))
	for _, r := range value {
		out = append(out, transform(r))
	}
	return out
}

func normalizeDecimalDigit(r rune) rune {
	if r >= '0' && r <= '9' {
		return r
	}
	for _, table := range unicode.Digit.R16 {
		if uint32(r) < uint32(table.Lo) || uint32(r) > uint32(table.Hi) {
			continue
		}
		offset := uint32(r) - uint32(table.Lo)
		if offset%uint32(table.Stride) == 0 {
			return '0' + rune((offset/uint32(table.Stride))%10)
		}
	}
	for _, table := range unicode.Digit.R32 {
		if uint32(r) < table.Lo || uint32(r) > table.Hi {
			continue
		}
		offset := uint32(r) - table.Lo
		if offset%uint32(table.Stride) == 0 {
			return '0' + rune((offset/uint32(table.Stride))%10)
		}
	}
	return r
}

func Atoi(value string) (int, error) {
	return strconv.Atoi(NormalizeDecimalDigits(value))
}

func ParseInt(value string, base, bitSize int) (int64, error) {
	return strconv.ParseInt(NormalizeDecimalDigits(value), base, bitSize)
}
