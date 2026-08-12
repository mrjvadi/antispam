// plural.go implements plan 013 §8.5's first requirement: counts must be
// rendered via CLDR plural branches ("one"/"other" and whatever other
// categories a language needs), never a raw %d spliced into one fixed
// sentence — a fixed sentence is wrong for any language whose grammar
// changes with the count (obviously English's "1 file" vs "2 files", but
// also languages this project hasn't shipped yet with richer category
// sets).
package locale

import "fmt"

// PluralCategory is a CLDR plural category name. Only the two categories
// every currently-shipped locale (fa, en — see DefaultManifest) actually
// needs are defined; a future locale with more categories (Arabic's six,
// Russian's four) adds its own constants here when it ships, rather than
// them being guessed at now.
type PluralCategory string

const (
	PluralOne   PluralCategory = "one"
	PluralOther PluralCategory = "other"
)

// PluralCategoryFor resolves n's CLDR plural category for lang.
//
//   - Fa: Persian's CLDR plural rule has exactly one category, "other" —
//     Persian nouns don't inflect for count the way English does, so every
//     n (including 1) resolves to "other".
//   - En: CLDR's standard two-category rule — n == 1 is "one", everything
//     else (including 0 and negative n, per CLDR) is "other".
//   - Any other Lang (not yet a shipped locale): falls back to the same
//     one/other split as En. That is the correct CLDR rule for a large
//     share of languages, but it is NOT exact for every language a future
//     rollout wave might add (e.g. Wave 1's Arabic and Russian need more
//     categories) — this fallback exists so the function is total, not as
//     a claim that it's already correct for every future locale.
func PluralCategoryFor(lang Lang, n int) PluralCategory {
	switch lang {
	case Fa:
		return PluralOther
	default:
		if n == 1 {
			return PluralOne
		}
		return PluralOther
	}
}

// PluralForms holds a countable message's CLDR-branch templates, keyed by
// category. Each template is an fmt.Sprintf-style format string with
// exactly one %d verb for the count (matching prog.md §53's "Parameterized
// messages... Safe formatting" — these plug into locale.T's existing
// interpolation once a catalog schema for plural keys is designed, a
// Phase C item not started yet; PluralForms/FormatPlural stand alone as
// pure logic in the meantime, same "foundation before wiring" precedent as
// every other Phase C sub-step this session).
type PluralForms map[PluralCategory]string

// FormatPlural selects the CLDR-correct template for n in lang and
// interpolates n into it. If forms has no entry for the resolved category,
// it falls back to forms[PluralOther] (a form every PluralForms value is
// expected to define, matching CLDR's own "other" as the universal
// catch-all category). ok is false only when forms is missing PluralOther
// too — a malformed catalog entry, not a normal runtime condition.
func FormatPlural(lang Lang, n int, forms PluralForms) (string, bool) {
	cat := PluralCategoryFor(lang, n)
	tmpl, ok := forms[cat]
	if !ok {
		tmpl, ok = forms[PluralOther]
		if !ok {
			return "", false
		}
	}
	return fmt.Sprintf(tmpl, n), true
}
