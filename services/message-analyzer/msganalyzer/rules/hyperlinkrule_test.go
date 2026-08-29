package rules

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// hyperlinkrule_test.go covers HyperlinkRule (هایپرلینک, 2026-08-29
// explicit user request "قفل هایپر لینک هم اضافه کن") — deliberately a
// separate lock from LinkRule/«قفل لینک»: a text_link entity is a
// markdown-style masked link (visible text hides the real URL), and an
// admin may want this on independently of the plain-URL lock.

func TestHyperlinkRule_FlagsOnlyWhenEnabledAndEntityPresent(t *testing.T) {
	rule := HyperlinkRule{}

	t.Run("disabled: never flags even with a text_link entity", func(t *testing.T) {
		pctx := &PipelineContext{
			Event:    models.TextEvent{Entities: []models.MessageEntity{{Type: "text_link", URL: "https://spam.example"}}},
			Settings: groupsettings.Settings{BlockHyperlink: false},
		}
		if rule.Applies(pctx) {
			t.Fatal("Applies should be false when BlockHyperlink is off")
		}
	})

	t.Run("enabled + text_link entity: flags", func(t *testing.T) {
		pctx := &PipelineContext{
			Event:    models.TextEvent{Entities: []models.MessageEntity{{Type: "text_link", URL: "https://spam.example"}}},
			Settings: groupsettings.Settings{BlockHyperlink: true},
		}
		result, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if len(result.Violations) != 1 || result.Violations[0].Type != models.ViolationHyperlink {
			t.Errorf("violations = %+v, want one hyperlink violation", result.Violations)
		}
	})

	t.Run("enabled, plain url entity (not masked): does not flag", func(t *testing.T) {
		pctx := &PipelineContext{
			Event:    models.TextEvent{Entities: []models.MessageEntity{{Type: "url"}}},
			Settings: groupsettings.Settings{BlockHyperlink: true},
		}
		result, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if len(result.Violations) != 0 {
			t.Errorf("violations = %+v, want none — a plain url entity is not a masked hyperlink", result.Violations)
		}
	})

	t.Run("enabled, no entities: does not flag", func(t *testing.T) {
		pctx := &PipelineContext{
			Event:    models.TextEvent{},
			Settings: groupsettings.Settings{BlockHyperlink: true},
		}
		result, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if len(result.Violations) != 0 {
			t.Errorf("violations = %+v, want none", result.Violations)
		}
	})
}
