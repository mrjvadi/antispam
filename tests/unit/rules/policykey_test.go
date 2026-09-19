package rules_test

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer/rules"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// policykey_test.go covers plan 034 (Plan 019 Phase B, sub-step 2): every
// Rule that now sets Violation.PolicyKey (mirroring
// groupsettings.BlockFieldsToPolicyKeys()'s existing mapping table) is
// pinned here directly, one assertion per rule, so a future edit that
// drops or typos a key fails loudly instead of silently going inert.

// combiningAcuteAccent is U+0301 COMBINING ACUTE ACCENT — category Mn,
// exactly what ZalgoRule counts (same fixture as checks_lang_test.go).
const combiningAcuteAccent = "́"

func TestRuleViolations_CarryExpectedPolicyKey(t *testing.T) {
	cases := []struct {
		name string
		rule rules.Rule
		pctx *rules.PipelineContext
		want models.PolicyKey
	}{
		{
			// BlockForwarded must be set explicitly now (2026-08-29
			// redesign): ForwardedRule.Evaluate itself picks among three
			// independent PolicyKeys (forward.any/forward.channel/
			// forward.user) based on which lock is actually on, rather
			// than the old design where any IsForwarded message matched
			// unconditionally regardless of settings.
			"ForwardedRule", rules.ForwardedRule{},
			&rules.PipelineContext{Event: models.TextEvent{IsForwarded: true}, Settings: groupsettings.Settings{BlockForwarded: true}},
			"forward.any",
		},
		{
			"InlineBotRule", rules.InlineBotRule{},
			&rules.PipelineContext{Event: models.TextEvent{IsInlineBot: true}},
			"content.inline_bot",
		},
		{
			"CyrillicRule", rules.CyrillicRule{},
			&rules.PipelineContext{Normalized: "привет"},
			"content.script.cyrillic",
		},
		{
			"EnglishTextRule", rules.EnglishTextRule{},
			&rules.PipelineContext{Normalized: "hello world"},
			"content.script.english",
		},
		{
			"PersianTextRule", rules.PersianTextRule{},
			&rules.PipelineContext{Normalized: "سلام دنیا"},
			"content.script.persian",
		},
		{
			"ZalgoRule", rules.ZalgoRule{},
			&rules.PipelineContext{Normalized: "a" + strings.Repeat(combiningAcuteAccent, 6)},
			"content.script.zalgo",
		},
		{
			"EmojiRule", rules.EmojiRule{},
			&rules.PipelineContext{Normalized: strings.Repeat("\U0001F389", 5)},
			"content.emoji_excess",
		},
		{
			"MentionRule", rules.MentionRule{},
			&rules.PipelineContext{Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "mention"}}}},
			"content.mention_spam",
		},
		{
			"DuplicateMessageRule", rules.DuplicateMessageRule{},
			&rules.PipelineContext{DuplicateCount: 2},
			"content.duplicate",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := tc.rule.Evaluate(context.Background(), tc.pctx)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(res.Violations) != 1 {
				t.Fatalf("got %d violations, want exactly 1 (fixture didn't trigger the rule)", len(res.Violations))
			}
			if got := res.Violations[0].PolicyKey; got != tc.want {
				t.Errorf("PolicyKey = %q, want %q", got, tc.want)
			}
		})
	}
}
