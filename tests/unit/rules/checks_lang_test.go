package rules_test

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer/rules"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// checks_lang_test.go covers plan 003: the six heuristic content rules in
// services/message-analyzer/msganalyzer/rules/checks_lang.go — the only
// rules in the codebase that carry a Confidence score, routing them to the
// Review Queue instead of an automatic action. Pure functions over
// PipelineContext, no I/O.

func TestCyrillicRule(t *testing.T) {
	rule := rules.CyrillicRule{}

	t.Run("Applies gated by setting", func(t *testing.T) {
		if rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockCyrillic: false}}) {
			t.Error("should not apply when BlockCyrillic is off")
		}
		if !rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockCyrillic: true}}) {
			t.Error("should apply when BlockCyrillic is on")
		}
	})

	t.Run("positive: cyrillic text", func(t *testing.T) {
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: "привет"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 1 || res.Violations[0].Type != models.ViolationCyrillic {
			t.Fatalf("got %+v, want exactly one ViolationCyrillic", res.Violations)
		}
	})

	t.Run("negative: latin + arabic, no cyrillic", func(t *testing.T) {
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: "hello سلام"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 0 {
			t.Fatalf("got %+v, want no violations", res.Violations)
		}
	})
}

func TestEnglishTextRule(t *testing.T) {
	rule := rules.EnglishTextRule{}

	t.Run("Applies gated by setting", func(t *testing.T) {
		if rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockEnglishText: false}}) {
			t.Error("should not apply when BlockEnglishText is off")
		}
		if !rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockEnglishText: true}}) {
			t.Error("should apply when BlockEnglishText is on")
		}
	})

	t.Run("positive: latin dominates", func(t *testing.T) {
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: "hello world"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 1 || res.Violations[0].Type != models.ViolationEnglishText {
			t.Fatalf("got %+v, want exactly one ViolationEnglishText", res.Violations)
		}
	})

	t.Run("negative: arabic dominates", func(t *testing.T) {
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: "سلام"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 0 {
			t.Fatalf("got %+v, want no violations", res.Violations)
		}
	})

	t.Run("boundary: below scriptClassifyMinLetters does not trigger", func(t *testing.T) {
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: "abc"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 0 {
			t.Fatalf("3-letter latin word got %+v, want no violations (below the 4-letter floor)", res.Violations)
		}
	})

	t.Run("boundary: at scriptClassifyMinLetters triggers", func(t *testing.T) {
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: "abcd"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 1 {
			t.Fatalf("4-letter latin word got %+v, want exactly one violation (at the 4-letter floor)", res.Violations)
		}
	})
}

func TestPersianTextRule(t *testing.T) {
	rule := rules.PersianTextRule{}

	t.Run("Applies gated by setting", func(t *testing.T) {
		if rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockPersianText: false}}) {
			t.Error("should not apply when BlockPersianText is off")
		}
		if !rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockPersianText: true}}) {
			t.Error("should apply when BlockPersianText is on")
		}
	})

	t.Run("positive: arabic/persian dominates", func(t *testing.T) {
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: "سلام دوست"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 1 || res.Violations[0].Type != models.ViolationPersianText {
			t.Fatalf("got %+v, want exactly one ViolationPersianText", res.Violations)
		}
	})

	t.Run("negative: latin dominates", func(t *testing.T) {
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: "hello"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 0 {
			t.Fatalf("got %+v, want no violations", res.Violations)
		}
	})

	t.Run("EnglishTextRule and PersianTextRule never both fire on the same input", func(t *testing.T) {
		for _, text := range []string{"hello world", "سلام دوست", "hello سلام", "abc"} {
			pctx := &rules.PipelineContext{Normalized: text}
			enRes, err := rules.EnglishTextRule{}.Evaluate(context.Background(), pctx)
			if err != nil {
				t.Fatalf("EnglishTextRule(%q): %v", text, err)
			}
			faRes, err := rules.PersianTextRule{}.Evaluate(context.Background(), pctx)
			if err != nil {
				t.Fatalf("PersianTextRule(%q): %v", text, err)
			}
			if len(enRes.Violations) > 0 && len(faRes.Violations) > 0 {
				t.Fatalf("both EnglishTextRule and PersianTextRule fired on %q — comparative logic broken", text)
			}
		}
	})
}

func TestZalgoRule(t *testing.T) {
	rule := rules.ZalgoRule{}
	// U+0301 COMBINING ACUTE ACCENT — category Mn, exactly what the rule counts.
	const combiningMark = "́"

	t.Run("Applies gated by setting", func(t *testing.T) {
		if rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockZalgo: false}}) {
			t.Error("should not apply when BlockZalgo is off")
		}
		if !rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockZalgo: true}}) {
			t.Error("should apply when BlockZalgo is on")
		}
	})

	t.Run("positive: 6+ combining marks", func(t *testing.T) {
		text := "a" + strings.Repeat(combiningMark, 6)
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: text})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 1 || res.Violations[0].Type != models.ViolationZalgo {
			t.Fatalf("got %+v, want exactly one ViolationZalgo", res.Violations)
		}
	})

	t.Run("negative: 2 combining marks", func(t *testing.T) {
		text := "a" + strings.Repeat(combiningMark, 2)
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: text})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 0 {
			t.Fatalf("got %+v, want no violations", res.Violations)
		}
	})
}

func TestEmojiRule(t *testing.T) {
	rule := rules.EmojiRule{}
	const emoji = "🎉" // U+1F389, in the 0x1F300-0x1FAFF range emojiRanges covers

	t.Run("Applies gated by setting", func(t *testing.T) {
		if rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockEmoji: false}}) {
			t.Error("should not apply when BlockEmoji is off")
		}
		if !rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockEmoji: true}}) {
			t.Error("should apply when BlockEmoji is on")
		}
	})

	t.Run("positive: 5 emoji", func(t *testing.T) {
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: strings.Repeat(emoji, 5)})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 1 || res.Violations[0].Type != models.ViolationEmoji {
			t.Fatalf("got %+v, want exactly one ViolationEmoji", res.Violations)
		}
	})

	t.Run("negative: 2 emoji", func(t *testing.T) {
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: strings.Repeat(emoji, 2)})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 0 {
			t.Fatalf("got %+v, want no violations", res.Violations)
		}
	})

	t.Run("boundary: 4 emoji does not trigger", func(t *testing.T) {
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: strings.Repeat(emoji, 4)})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 0 {
			t.Fatalf("4 emoji got %+v, want no violations (below the 5-emoji threshold)", res.Violations)
		}
	})

	t.Run("boundary: 5 emoji triggers", func(t *testing.T) {
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Normalized: strings.Repeat(emoji, 5)})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 1 {
			t.Fatalf("5 emoji got %+v, want exactly one violation (at the 5-emoji threshold)", res.Violations)
		}
	})
}

func TestMentionRule(t *testing.T) {
	rule := rules.MentionRule{}

	t.Run("Applies gated by setting", func(t *testing.T) {
		if rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockMention: false}}) {
			t.Error("should not apply when BlockMention is off")
		}
		if !rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockMention: true}}) {
			t.Error("should apply when BlockMention is on")
		}
	})

	t.Run("positive: one mention entity", func(t *testing.T) {
		pctx := &rules.PipelineContext{
			Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "mention"}}},
		}
		res, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 1 || res.Violations[0].Type != models.ViolationMention {
			t.Fatalf("got %+v, want exactly one ViolationMention", res.Violations)
		}
	})

	t.Run("negative: no entities", func(t *testing.T) {
		res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 0 {
			t.Fatalf("got %+v, want no violations", res.Violations)
		}
	})
}

// TestSixContentRulesAllScoreBelowReviewThreshold proves all six rules set
// a non-nil Confidence below the default 0.7 review threshold — the exact
// thing that routes their findings to the Review Queue instead of an
// automatic action. This is the test that would catch someone "cleaning
// up" the Confidence field and silently turning six heuristic rules into
// auto-acting ones.
func TestSixContentRulesAllScoreBelowReviewThreshold(t *testing.T) {
	const reviewThreshold = 0.7
	ctx := context.Background()

	type namedRule struct {
		name string
		pctx *rules.PipelineContext
		eval func(context.Context, *rules.PipelineContext) (rules.RuleResult, error)
	}
	named := []namedRule{
		{"CyrillicRule", &rules.PipelineContext{Normalized: "привет"}, rules.CyrillicRule{}.Evaluate},
		{"EnglishTextRule", &rules.PipelineContext{Normalized: "hello world"}, rules.EnglishTextRule{}.Evaluate},
		{"PersianTextRule", &rules.PipelineContext{Normalized: "سلام دوست"}, rules.PersianTextRule{}.Evaluate},
		{"ZalgoRule", &rules.PipelineContext{Normalized: "a" + strings.Repeat("́", 6)}, rules.ZalgoRule{}.Evaluate},
		{"EmojiRule", &rules.PipelineContext{Normalized: strings.Repeat("🎉", 5)}, rules.EmojiRule{}.Evaluate},
		{"MentionRule", &rules.PipelineContext{Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "mention"}}}}, rules.MentionRule{}.Evaluate},
	}

	for _, tc := range named {
		t.Run(tc.name, func(t *testing.T) {
			res, err := tc.eval(ctx, tc.pctx)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(res.Violations) != 1 {
				t.Fatalf("got %d violations, want exactly 1", len(res.Violations))
			}
			v := res.Violations[0]
			if v.Confidence == nil {
				t.Fatal("Confidence is nil — this rule would now auto-act instead of routing to Review Queue")
			}
			if *v.Confidence >= reviewThreshold {
				t.Fatalf("Confidence = %v, want < %v (the review threshold)", *v.Confidence, reviewThreshold)
			}
		})
	}
}
