package rules_test

import (
	"context"
	"testing"
	"unicode/utf16"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer/rules"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// plan089_phase2_test.go covers plan 089 Phase 2 (2026-08-16, DigiAnti
// lock-parity batch): PlainTextRule/NumbersRule/CodeRule/BoldRule/
// ItalicRule, plus MentionRule/ForwardedRule's new AllowedUsernames/
// AllowedForwardSources whitelist behavior.

func TestPlainTextRule(t *testing.T) {
	rule := rules.PlainTextRule{}

	if rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockPlainText: false}}) {
		t.Error("should not apply when BlockPlainText is off")
	}
	if !rule.Applies(&rules.PipelineContext{Settings: groupsettings.Settings{BlockPlainText: true}}) {
		t.Error("should apply when BlockPlainText is on")
	}

	res, err := rule.Evaluate(context.Background(), &rules.PipelineContext{Event: models.TextEvent{Text: "hello"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Violations) != 1 || res.Violations[0].Type != models.ViolationPlainText {
		t.Fatalf("got %+v, want exactly one ViolationPlainText", res.Violations)
	}

	res, err = rule.Evaluate(context.Background(), &rules.PipelineContext{Event: models.TextEvent{Text: ""}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Violations) != 0 {
		t.Fatalf("empty text: got %+v, want no violations", res.Violations)
	}
}

func TestEntityPresenceRules(t *testing.T) {
	tests := []struct {
		name    string
		applies func(groupsettings.Settings) bool
		rule    interface {
			Applies(*rules.PipelineContext) bool
			Evaluate(context.Context, *rules.PipelineContext) (rules.RuleResult, error)
		}
		matchType   string
		wantViolate models.ViolationType
	}{
		{"NumbersRule/phone_number", func(s groupsettings.Settings) bool { return s.BlockNumbers }, rules.NumbersRule{}, "phone_number", models.ViolationNumbers},
		{"CodeRule/code", func(s groupsettings.Settings) bool { return s.BlockCode }, rules.CodeRule{}, "code", models.ViolationCode},
		{"CodeRule/pre", func(s groupsettings.Settings) bool { return s.BlockCode }, rules.CodeRule{}, "pre", models.ViolationCode},
		{"BoldRule/bold", func(s groupsettings.Settings) bool { return s.BlockBold }, rules.BoldRule{}, "bold", models.ViolationBold},
		{"ItalicRule/italic", func(s groupsettings.Settings) bool { return s.BlockItalic }, rules.ItalicRule{}, "italic", models.ViolationItalic},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			onCtx := &rules.PipelineContext{Event: models.TextEvent{Text: "x", Entities: []models.MessageEntity{{Type: tt.matchType, Offset: 0, Length: 1}}}}
			res, err := tt.rule.Evaluate(context.Background(), onCtx)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(res.Violations) != 1 || res.Violations[0].Type != tt.wantViolate {
				t.Fatalf("got %+v, want exactly one %s", res.Violations, tt.wantViolate)
			}

			offCtx := &rules.PipelineContext{Event: models.TextEvent{Text: "x", Entities: []models.MessageEntity{{Type: "url", Offset: 0, Length: 1}}}}
			res, err = tt.rule.Evaluate(context.Background(), offCtx)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(res.Violations) != 0 {
				t.Fatalf("unrelated entity type: got %+v, want no violations", res.Violations)
			}
		})
	}
}

// TestMentionRule_AllowedUsernames guards the UTF-16 entity-offset
// extraction (entityText, checks_lang.go) that this whitelist depends on —
// the message text includes a non-BMP emoji BEFORE the mention, which is
// exactly the case that silently misaligns a naive byte- or rune-based
// slice (Telegram's own Offset/Length are UTF-16 code-unit counts: 🎉 is
// 2 UTF-16 units but 1 Go rune and 4 UTF-8 bytes).
func TestMentionRule_AllowedUsernames(t *testing.T) {
	rule := rules.MentionRule{}
	text := "🎉 hello @alice"
	// UTF-16 offset of "@alice": "🎉 hello " is 2 (surrogate pair) + 8 = 10
	// UTF-16 units in.
	units := utf16.Encode([]rune(text))
	mentionStart := len(utf16.Encode([]rune("🎉 hello ")))
	mentionLen := len(utf16.Encode([]rune("@alice")))
	if mentionStart+mentionLen > len(units) {
		t.Fatalf("test fixture offset math is wrong: %d+%d > %d", mentionStart, mentionLen, len(units))
	}
	entity := models.MessageEntity{Type: "mention", Offset: mentionStart, Length: mentionLen}

	t.Run("not whitelisted: violates", func(t *testing.T) {
		pctx := &rules.PipelineContext{
			Settings: groupsettings.Settings{BlockMention: true},
			Event:    models.TextEvent{Text: text, Entities: []models.MessageEntity{entity}},
		}
		res, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 1 {
			t.Fatalf("got %+v, want one violation for a non-whitelisted mention", res.Violations)
		}
	})

	t.Run("whitelisted via AllowedUsernames: passes through", func(t *testing.T) {
		pctx := &rules.PipelineContext{
			Settings: groupsettings.Settings{BlockMention: true, AllowedUsernames: []string{"@alice"}},
			Event:    models.TextEvent{Text: text, Entities: []models.MessageEntity{entity}},
		}
		res, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 0 {
			t.Fatalf("got %+v, want no violations for a whitelisted @username", res.Violations)
		}
	})

	t.Run("text_mention entity type is never whitelistable", func(t *testing.T) {
		pctx := &rules.PipelineContext{
			Settings: groupsettings.Settings{BlockMention: true, AllowedUsernames: []string{"@alice"}},
			Event:    models.TextEvent{Text: text, Entities: []models.MessageEntity{{Type: "text_mention", Offset: mentionStart, Length: mentionLen}}},
		}
		res, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 1 {
			t.Fatalf("got %+v, want a violation — text_mention has no @username substring to whitelist", res.Violations)
		}
	})
}

func TestForwardedRule_AllowedForwardSources(t *testing.T) {
	rule := rules.ForwardedRule{}

	t.Run("not whitelisted: violates", func(t *testing.T) {
		pctx := &rules.PipelineContext{
			Settings: groupsettings.Settings{BlockForwarded: true},
			Event:    models.TextEvent{IsForwarded: true, ForwardSource: "@othernews"},
		}
		res, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 1 {
			t.Fatalf("got %+v, want one violation for a non-whitelisted forward source", res.Violations)
		}
	})

	t.Run("whitelisted source: passes through", func(t *testing.T) {
		pctx := &rules.PipelineContext{
			Settings: groupsettings.Settings{BlockForwarded: true, AllowedForwardSources: []string{"@ournews"}},
			Event:    models.TextEvent{IsForwarded: true, ForwardSource: "@ournews"},
		}
		res, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 0 {
			t.Fatalf("got %+v, want no violations for a whitelisted forward source", res.Violations)
		}
	})

	t.Run("forward with no source identity (e.g. from a user) is not whitelistable, still violates", func(t *testing.T) {
		pctx := &rules.PipelineContext{
			Settings: groupsettings.Settings{BlockForwarded: true, AllowedForwardSources: []string{"@ournews"}},
			Event:    models.TextEvent{IsForwarded: true, ForwardSource: ""},
		}
		res, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Violations) != 1 {
			t.Fatalf("got %+v, want one violation", res.Violations)
		}
	})
}
