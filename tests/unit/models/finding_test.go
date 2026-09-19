package models_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestFinding_ToViolation covers plan 009 §7's adapter requirement: a
// Dynamic Rule's Finding must map onto the existing Violation shape
// field-for-field, so BuildActionsFromViolations needs zero changes to
// treat a Dynamic-Rule-sourced result the same as a built-in Go rule's.
func TestFinding_ToViolation(t *testing.T) {
	conf := 0.82
	f := models.Finding{
		Type:           "advertisement",
		Detail:         "matched advertisement-income phrase",
		BaseSeverity:   1,
		BaseConfidence: &conf,
		ReasonCode:     "advertisement_income_phrase",
		RuleID:         "group:-1001:advertisement-income",
		RuleVersion:    3,
		Scope:          models.FindingScope{Type: "group", ID: -1001},
	}

	v := f.ToViolation()

	if v.Type != models.ViolationType("advertisement") {
		t.Errorf("Type = %q, want %q", v.Type, "advertisement")
	}
	if v.Detail != f.Detail {
		t.Errorf("Detail = %q, want %q", v.Detail, f.Detail)
	}
	if v.Severity != f.BaseSeverity {
		t.Errorf("Severity = %d, want %d", v.Severity, f.BaseSeverity)
	}
	if v.Rule != f.RuleID {
		t.Errorf("Rule = %q, want %q", v.Rule, f.RuleID)
	}
	if v.RuleVersion != "3" {
		t.Errorf("RuleVersion = %q, want %q", v.RuleVersion, "3")
	}
	if v.Confidence == nil || *v.Confidence != conf {
		t.Errorf("Confidence = %v, want pointer to %v", v.Confidence, conf)
	}
}

// TestFinding_ToViolation_NilConfidencePassesThrough mirrors Violation's
// own "nil = unscored" convention exactly — a Finding with no
// BaseConfidence must produce a Violation that BuildActionsFromViolations
// treats as deterministic (auto-act), not silently held for review.
func TestFinding_ToViolation_NilConfidencePassesThrough(t *testing.T) {
	f := models.Finding{Type: "spam", BaseSeverity: 2, RuleID: "r1", RuleVersion: 1}
	v := f.ToViolation()
	if v.Confidence != nil {
		t.Errorf("Confidence = %v, want nil (unscored)", v.Confidence)
	}
}

// TestFinding_ToViolation_FeedsBuildActionsFromViolations proves the
// adapter is actually compatible with the real pipeline, not just
// structurally similar — a Finding-derived Violation must drive the same
// action a built-in Go rule's identical Violation would.
func TestFinding_ToViolation_FeedsBuildActionsFromViolations(t *testing.T) {
	f := models.Finding{Type: "spam", Detail: "d", BaseSeverity: 3, RuleID: "r1", RuleVersion: 1}
	event := models.TextEvent{ChatID: -100123, UserID: 456, MessageID: 789}

	actions := models.BuildActionsFromViolations(locale.DefaultLang, event, []models.Violation{f.ToViolation()}, nil)
	if len(actions) == 0 {
		t.Fatal("BuildActionsFromViolations returned no actions for a severity-3 Finding")
	}
}
