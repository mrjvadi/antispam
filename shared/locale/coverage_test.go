package locale

import "testing"

// coverage_test.go covers plan 046 (Plan 013 Phase C, sub-step 3): the two
// purely mechanical §8.4 activation checks — key coverage/placeholder
// parity, and forbidden control characters.

func TestCheckCatalogCoverage_NoIssuesWhenIdentical(t *testing.T) {
	source := map[string]string{"a": "hello %s", "b": "plain"}
	candidate := map[string]string{"a": "سلام %s", "b": "متن"}
	issues := CheckCatalogCoverage(source, candidate)
	if len(issues) != 0 {
		t.Errorf("got %v, want no issues", issues)
	}
}

func TestCheckCatalogCoverage_MissingKey(t *testing.T) {
	source := map[string]string{"a": "hello", "b": "world"}
	candidate := map[string]string{"a": "سلام"}
	issues := CheckCatalogCoverage(source, candidate)
	if len(issues) != 1 || issues[0].Key != "b" {
		t.Fatalf("got %v, want exactly one issue for key b", issues)
	}
}

func TestCheckCatalogCoverage_PlaceholderCountMismatch(t *testing.T) {
	source := map[string]string{"a": "you have %d messages from %s"}
	candidate := map[string]string{"a": "%s پیام دارید"} // dropped %d
	issues := CheckCatalogCoverage(source, candidate)
	if len(issues) != 1 || issues[0].Key != "a" {
		t.Fatalf("got %v, want exactly one placeholder-mismatch issue for key a", issues)
	}
}

func TestCheckCatalogCoverage_PlaceholderTypeMismatch(t *testing.T) {
	source := map[string]string{"a": "%d items"}
	candidate := map[string]string{"a": "%s items"} // %d became %s
	issues := CheckCatalogCoverage(source, candidate)
	if len(issues) != 1 {
		t.Fatalf("got %v, want exactly one issue", issues)
	}
}

func TestCheckCatalogCoverage_PlaceholderReorderMismatch(t *testing.T) {
	source := map[string]string{"a": "%s has %d points"}
	candidate := map[string]string{"a": "%d points for %s"} // same verbs, different order
	issues := CheckCatalogCoverage(source, candidate)
	if len(issues) != 1 {
		t.Fatalf("got %v, want exactly one issue (order matters for Sprintf positional args)", issues)
	}
}

func TestCheckCatalogCoverage_LiteralPercentNotCountedAsVerb(t *testing.T) {
	source := map[string]string{"a": "100%% complete"}
	candidate := map[string]string{"a": "۱۰۰%% تکمیل"}
	issues := CheckCatalogCoverage(source, candidate)
	if len(issues) != 0 {
		t.Errorf("got %v, want no issues (%%%% is a literal percent, not a verb)", issues)
	}
}

func TestCheckCatalogCoverage_ExtraKeyInCandidateIsNotAnIssue(t *testing.T) {
	// Coverage is source-driven: a candidate having MORE keys than source
	// isn't a coverage gap (it might be ahead, e.g. mid-migration).
	source := map[string]string{"a": "hello"}
	candidate := map[string]string{"a": "سلام", "b": "extra"}
	issues := CheckCatalogCoverage(source, candidate)
	if len(issues) != 0 {
		t.Errorf("got %v, want no issues", issues)
	}
}

func TestForbiddenControlChars_CleanCatalog(t *testing.T) {
	catalog := map[string]string{"a": "line one\nline two", "b": "plain text"}
	issues := ForbiddenControlChars(catalog)
	if len(issues) != 0 {
		t.Errorf("got %v, want no issues (newline is allowed)", issues)
	}
}

func TestForbiddenControlChars_DetectsControlCharacter(t *testing.T) {
	catalog := map[string]string{"a": "hello\x00world"} // embedded NUL
	issues := ForbiddenControlChars(catalog)
	if len(issues) != 1 || issues[0].Key != "a" {
		t.Fatalf("got %v, want exactly one issue for key a", issues)
	}
}

func TestForbiddenControlChars_DetectsBellCharacter(t *testing.T) {
	catalog := map[string]string{"a": "beep\x07"}
	issues := ForbiddenControlChars(catalog)
	if len(issues) != 1 {
		t.Fatalf("got %v, want exactly one issue", issues)
	}
}

// TestRealCatalogs_PassCoverageGate is the actual value of this gate: run
// it against the live embedded fa/en catalogs, not just synthetic
// fixtures. fa is DefaultLang, the natural source of truth to check en
// against — matches plan 043's own inventory finding (zero key drift
// between the two), now enforced as a real, ongoing test rather than a
// one-off manual check.
func TestRealCatalogs_PassCoverageGate(t *testing.T) {
	live := snapshotCatalog()
	source, ok := live[Fa]
	if !ok {
		t.Fatal("fa catalog not loaded")
	}
	candidate, ok := live[En]
	if !ok {
		t.Fatal("en catalog not loaded")
	}
	if issues := CheckCatalogCoverage(source, candidate); len(issues) != 0 {
		t.Errorf("fa->en coverage issues: %v", issues)
	}
	if issues := ForbiddenControlChars(source); len(issues) != 0 {
		t.Errorf("fa control-char issues: %v", issues)
	}
	if issues := ForbiddenControlChars(candidate); len(issues) != 0 {
		t.Errorf("en control-char issues: %v", issues)
	}
}

// TestRealCatalogs_EveryEmojiPlaceholderNameIsRegistered is the automated
// guard for a real bug found and fixed 2026-08-10 (plan 080): {emoji:locks}
// (plural — the registered name is "lock", singular) was used 60 times
// across the settingsui pilot's domain/status labels, introduced by an
// earlier same-day pass (plan 072) and undetected until manually checked.
// An unrecognized emoji name is left as literal text by
// expandEmojiPlaceholdersWith (see TestExpandEmojiPlaceholderUnknownNameLeftLiteral),
// never an error or a blank — so a typo'd name silently ships broken UI
// text with zero test failure. TestRealCatalogs_PassCoverageGate above
// checks fa/en key parity and placeholder *shape* (%s/%d counts and
// order), not emoji *names* against the registry — a real, separate gap
// this test closes.
func TestRealCatalogs_EveryEmojiPlaceholderNameIsRegistered(t *testing.T) {
	registry := snapshotEmojiRegistry()
	live := snapshotCatalog()
	for lang, cat := range live {
		for key, tmpl := range cat {
			for _, m := range emojiPlaceholderRE.FindAllStringSubmatch(tmpl, -1) {
				name := m[1]
				if _, ok := registry[name]; !ok {
					t.Errorf("%s[%q]: unregistered emoji name %q (renders as literal %q text, not an emoji)", lang, key, name, m[0])
				}
			}
		}
	}
}
