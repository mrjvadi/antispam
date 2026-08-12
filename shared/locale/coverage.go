package locale

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// CoverageIssue is one problem CheckCatalogCoverage found — Key is always
// set; Detail explains what's wrong. Plan 013 §8.4's activation gate names
// several checks (glossary compliance, native reviewer approval, RTL
// golden tests, command/profile description parity) that need external
// inputs this package doesn't have — this covers exactly the two purely
// mechanical checks §8.4 lists that are fully computable from two catalog
// maps alone: 100% key coverage, and placeholder/verb parity between a
// candidate catalog and its source.
type CoverageIssue struct {
	Key    string
	Detail string
}

// CheckCatalogCoverage compares candidate against source (typically
// DefaultLang's catalog) and reports every key that's missing entirely, or
// present but with a different set of fmt.Sprintf verbs (%s/%d/...) than
// the source — a placeholder-count/type mismatch would either panic at
// T()-call time (too few args) or silently drop content (too many),
// exactly what §8.4's "placeholder name/type... با source برابر" activation
// requirement exists to catch before a locale goes live, not after.
// Results are sorted by key for stable, diffable output.
func CheckCatalogCoverage(source, candidate map[string]string) []CoverageIssue {
	var issues []CoverageIssue
	for key, sourceTmpl := range source {
		candidateTmpl, ok := candidate[key]
		if !ok {
			issues = append(issues, CoverageIssue{Key: key, Detail: "missing from candidate catalog"})
			continue
		}
		sourceVerbs := sprintfVerbs(sourceTmpl)
		candidateVerbs := sprintfVerbs(candidateTmpl)
		if sourceVerbs != candidateVerbs {
			issues = append(issues, CoverageIssue{
				Key:    key,
				Detail: fmt.Sprintf("placeholder mismatch: source has %q, candidate has %q", sourceVerbs, candidateVerbs),
			})
		}
	}
	sort.Slice(issues, func(i, j int) bool { return issues[i].Key < issues[j].Key })
	return issues
}

// sprintfVerbs extracts the ordered sequence of fmt.Sprintf verb letters
// (the character after each unescaped '%') from tmpl — e.g. "%s used %d
// times" -> "sd". Doesn't attempt full fmt-syntax parsing (flags/width/
// precision), just enough to catch a translator dropping, reordering, or
// changing the type of a placeholder, which is the failure mode that
// actually breaks T() at render time.
func sprintfVerbs(tmpl string) string {
	var verbs strings.Builder
	runes := []rune(tmpl)
	for i := 0; i < len(runes); i++ {
		if runes[i] != '%' {
			continue
		}
		i++
		if i >= len(runes) {
			break
		}
		if runes[i] == '%' {
			continue // "%%" is a literal percent, not a verb
		}
		// Skip flags/width/precision digits and punctuation, stop at the
		// first letter — the verb itself.
		for i < len(runes) && !unicode.IsLetter(runes[i]) {
			i++
		}
		if i < len(runes) {
			verbs.WriteRune(runes[i])
		}
	}
	return verbs.String()
}

// ForbiddenControlChars reports every key in catalog whose value contains
// a raw control character (category Cc) other than the ones Telegram/JSON
// themselves treat as normal content — this catches an accidental paste of
// invisible/control bytes into a translation, which §8.4's "control
// character وجود ندارد" activation requirement exists to block. Newline is
// allowed (multi-line messages are normal); everything else in category Cc
// is not.
func ForbiddenControlChars(catalog map[string]string) []CoverageIssue {
	var issues []CoverageIssue
	for key, tmpl := range catalog {
		for _, r := range tmpl {
			if r == '\n' {
				continue
			}
			if unicode.IsControl(r) {
				issues = append(issues, CoverageIssue{
					Key:    key,
					Detail: fmt.Sprintf("contains forbidden control character U+%04X", r),
				})
				break
			}
		}
	}
	sort.Slice(issues, func(i, j int) bool { return issues[i].Key < issues[j].Key })
	return issues
}
