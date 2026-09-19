package analyzer_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// hasProfanityViolation reports whether result flags a profanity
// violation — ProfanityRule's own Evaluate (checks.go) is the only
// producer of models.ViolationProfanity.
func hasProfanityViolation(t *testing.T, result *msganalyzer.AnalysisResult) bool {
	t.Helper()
	for _, v := range result.Violations {
		if v.Type == models.ViolationProfanity {
			return true
		}
	}
	return false
}

// TestProfanity_EnglishAlwaysActive guards a real dormant-feature bug
// found 2026-08-13: PROFANITY_LIST_PATH defaulted to "" and was never set
// anywhere in this project, so ProfanityRule.Applies (len(pctx.Profanity)
// > 0) was always false — the rule has never fired once. Fixed by
// embedding real default word lists (services/message-analyzer/
// msganalyzer/profanity), with English always active regardless of the
// group's own language, per direct user request ("... بستگی به اون زبان
// که انتخاب شد + انگلیسی عمل کنه" — depending on the selected language,
// plus English).
func TestProfanity_EnglishAlwaysActive(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})
	ctx := context.Background()

	for _, lang := range []string{"en", "fa", ""} {
		settings := groupsettings.Settings{AntiSpamEnabled: true, Language: lang}
		result, err := az.AnalyzeWithSettings(ctx, event("you are a fucking idiot"), settings)
		if err != nil {
			t.Fatalf("lang=%q: AnalyzeWithSettings: %v", lang, err)
		}
		if !hasProfanityViolation(t, result) {
			t.Errorf("lang=%q: expected a profanity violation for an English profane word, got none (violations: %+v)", lang, result.Violations)
		}
	}
}

// TestProfanity_BlockProfanityFalseDisablesIt guards plan 089 Phase 0's own
// fix: an admin who explicitly turns the new /panel toggle off must
// actually stop the filter, proving BlockProfanity isn't just a dead field
// like the bug it fixes.
func TestProfanity_BlockProfanityFalseDisablesIt(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})
	ctx := context.Background()

	off := false
	settings := groupsettings.Settings{AntiSpamEnabled: true, Language: "en", BlockProfanity: &off}
	result, err := az.AnalyzeWithSettings(ctx, event("you are a fucking idiot"), settings)
	if err != nil {
		t.Fatalf("AnalyzeWithSettings: %v", err)
	}
	if hasProfanityViolation(t, result) {
		t.Errorf("BlockProfanity=false must disable the rule, got violations: %+v", result.Violations)
	}
}

// TestProfanity_PerLanguageList proves a group's own selected language
// contributes its own word list on top of English, and that a language's
// words are NOT flagged for a group that hasn't selected that language —
// this is the actual "depending on the selected language" half of the
// user's request, not just "load every language always."
func TestProfanity_PerLanguageList(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})
	ctx := context.Background()

	fa := groupsettings.Settings{AntiSpamEnabled: true, Language: "fa"}
	result, err := az.AnalyzeWithSettings(ctx, event("تو یک آدم کیری هستی"), fa)
	if err != nil {
		t.Fatalf("AnalyzeWithSettings: %v", err)
	}
	if !hasProfanityViolation(t, result) {
		t.Errorf("expected a profanity violation for a Persian profane word in a fa-language group, got none (violations: %+v)", result.Violations)
	}

	en := groupsettings.Settings{AntiSpamEnabled: true, Language: "en"}
	result, err = az.AnalyzeWithSettings(ctx, event("تو یک آدم کیری هستی"), en)
	if err != nil {
		t.Fatalf("AnalyzeWithSettings: %v", err)
	}
	if hasProfanityViolation(t, result) {
		t.Errorf("a Persian profane word must not be flagged for an en-language group (Persian's list isn't unioned in) — got violations: %+v", result.Violations)
	}
}

// TestProfanity_CleanMessageNoViolation is the negative control — an
// ordinary message in either language must never be flagged.
func TestProfanity_CleanMessageNoViolation(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})
	ctx := context.Background()

	for _, tc := range []struct {
		lang, text string
	}{
		{"fa", "سلام، حال شما چطور است؟"},
		{"en", "hello, how are you today?"},
	} {
		settings := groupsettings.Settings{AntiSpamEnabled: true, Language: tc.lang}
		result, err := az.AnalyzeWithSettings(ctx, event(tc.text), settings)
		if err != nil {
			t.Fatalf("lang=%q: AnalyzeWithSettings: %v", tc.lang, err)
		}
		if hasProfanityViolation(t, result) {
			t.Errorf("lang=%q: clean message flagged as profane: %+v", tc.lang, result.Violations)
		}
	}
}
