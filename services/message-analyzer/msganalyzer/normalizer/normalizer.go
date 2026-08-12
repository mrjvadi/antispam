// Package normalizer implements plan 009 Phase B's TextViews — a second,
// shadow-only normalization pipeline built specifically to close the two
// real gaps Phase A's characterization corpus found in the existing
// analyzer.normalize()/maskDigits pipeline (Persian/Arabic-Indic digits
// not masked; Arabic-script letter variants not folded onto their Persian
// equivalents). Per the plan's own instruction, this package runs
// alongside the legacy pipeline for comparison only — existing Rules keep
// consuming the legacy Normalized/Hash fields unchanged, and no dynamic
// Rule or AI logic is added in this phase. See analyzer.go's own shadow
// wiring (emitShadowComparison) for where the two pipelines are compared
// and metriced, never substituted.
package normalizer

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Version is carried on PipelineContext/evidence so a later Phase can tell
// which normalizer produced a given fingerprint once/if this ever becomes
// the live pipeline — plan 009 Phase B item 3.
const Version = "normalizer-v2-shadow-1"

// invisibleRe mirrors analyzer.go's own invisibleRe exactly — the shadow
// pipeline must not silently diverge on a dimension Phase A already
// characterized as correct (ZWNJ/invisible-character stripping in the
// detection view, plan 009 Phase A's own finding).
var invisibleRe = regexp.MustCompile(`[\x{200B}-\x{200F}\x{FEFF}\x{00AD}]`)

// digitRunRe extends the legacy `\d+` (ASCII-only under Go's RE2 engine)
// with the Persian (U+06F0-U+06F9) and Arabic-Indic (U+0660-U+0669) digit
// blocks — closing the exact gap
// tests/unit/analyzer/persian_corpus_test.go's TestPersian_DigitsNotMasked
// documented.
var digitRunRe = regexp.MustCompile(`[0-9\x{06F0}-\x{06F9}\x{0660}-\x{0669}]+`)

// arabicToPersianFold covers only the two letter pairs Phase A's corpus
// actually verified diverge in practice (Arabic Yeh/Kaf vs their Persian
// canonical forms) — deliberately not a larger guessed-at fold table;
// widening this needs its own verified characterization first.
var arabicToPersianFold = map[rune]rune{
	'ي': 'ی', // Arabic Yeh -> Persian Yeh
	'ك': 'ک', // Arabic Kaf -> Persian Keheh
}

// TextViews is Phase B's typed normalization result — four independent
// views, never conflated into one string the way legacy normalize()
// returns a single value used for everything.
type TextViews struct {
	// Canonical: NFC-normalized, invisible-character-stripped, Arabic/
	// Persian-letter-folded, diacritic-stripped, lowercased, whitespace-
	// collapsed. The shadow-pipeline equivalent of legacy normalize().
	Canonical string
	// Compact is Canonical with all whitespace removed — a stricter
	// matching view for near-duplicate detection where spacing tricks
	// (extra spaces inserted mid-word) are the evasion being defeated.
	Compact string
	// DigitMasked is Canonical with every digit run (ASCII + Persian +
	// Arabic-Indic) collapsed to a single placeholder.
	DigitMasked string
	// Tokens is Canonical split on whitespace — exposed directly since
	// SimHash and future dynamic-rule tokenizing both want this same split
	// and shouldn't each redo it slightly differently.
	Tokens []string
}

// Build computes all four views from raw in one pass over the input.
func Build(raw string) TextViews {
	canonical := canonicalize(raw)
	return TextViews{
		Canonical:   canonical,
		Compact:     removeAllWhitespace(canonical),
		DigitMasked: digitRunRe.ReplaceAllString(canonical, "0"),
		Tokens:      strings.Fields(canonical),
	}
}

func canonicalize(raw string) string {
	s := invisibleRe.ReplaceAllString(raw, "")
	s = norm.NFC.String(s)
	s = foldArabicToPersian(s)
	s = stripArabicDiacritics(s)
	s = strings.ToLower(s)
	return collapseWhitespace(s)
}

func foldArabicToPersian(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if folded, ok := arabicToPersianFold[r]; ok {
			b.WriteRune(folded)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// stripArabicDiacritics removes the core harakat block (fatha, damma,
// kasra, sukun, shadda, tanwin marks, U+064B-U+0652) plus superscript
// alef (U+0670) — exactly the marks
// tests/unit/analyzer/persian_corpus_test.go's TestPersian_DiacriticsNotStripped
// exercised. Quranic annotation marks (U+06D6-U+06ED) are deliberately
// left alone — they weren't part of the characterized corpus and
// stripping them wasn't verified as correct.
func stripArabicDiacritics(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 0x064B && r <= 0x0652) || r == 0x0670 {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func collapseWhitespace(s string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteRune(' ')
			}
			prevSpace = true
		} else {
			b.WriteRune(r)
			prevSpace = false
		}
	}
	return strings.TrimSpace(b.String())
}

func removeAllWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
