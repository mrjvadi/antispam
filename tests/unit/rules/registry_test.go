package rules_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer/rules"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestCrossGroupDoesNotShortCircuitLowerPriorityRules is the inverse of
// the test it replaces. CrossGroupRule used to be Definitive, suppressing
// every lower-priority rule on the theory that it had already reached the
// strongest possible verdict (a global ban). It no longer reaches any
// verdict at all — it is detection-only as of 2026-08-18 (see the rule's
// own doc comment) — so suppressing the rules that DO decide things would
// now mean a cross-group hit silently disables real moderation on that
// message.
func TestCrossGroupDoesNotShortCircuitLowerPriorityRules(t *testing.T) {
	registry := rules.NewRegistry(
		rules.CrossGroupRule{},
		rules.LongTextRule{Threshold: 10},
	)

	pctx := &rules.PipelineContext{
		Normalized:          "this text is definitely longer than ten characters",
		Settings:            groupsettings.Settings{CrossGroupEnabled: true},
		CrossGroupThreshold: 3,
		CrossGroupCount:     5, // triggers CrossGroupRule
	}

	res := registry.Run(context.Background(), pctx)

	if !hasViolation(res.Violations, models.ViolationCrossGroup) {
		t.Fatal("expected cross-group violation")
	}
	if !hasViolation(res.Violations, models.ViolationLongText) {
		t.Error("long-text rule must still run — cross-group no longer short-circuits anything")
	}
	if len(res.Skipped) != 0 {
		t.Errorf("expected no rules to be skipped, got %v", res.Skipped)
	}
}

func TestForwardedRuleAppliesGatesOnSetting(t *testing.T) {
	rule := rules.ForwardedRule{}

	disabled := &rules.PipelineContext{Settings: groupsettings.Settings{BlockForwarded: false}}
	if rule.Applies(disabled) {
		t.Error("ForwardedRule should not apply when BlockForwarded is off")
	}

	enabled := &rules.PipelineContext{Settings: groupsettings.Settings{BlockForwarded: true}}
	if !rule.Applies(enabled) {
		t.Error("ForwardedRule should apply when BlockForwarded is on")
	}
}

func TestFloodRuleThreshold(t *testing.T) {
	rule := rules.FloodRule{}
	pctx := &rules.PipelineContext{FloodCount: 11, FloodMax: 10}

	res, err := rule.Evaluate(context.Background(), pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !hasViolation(res.Violations, models.ViolationFlood) {
		t.Error("expected flood violation when count exceeds max")
	}
}

func hasViolation(vs []models.Violation, want models.ViolationType) bool {
	for _, v := range vs {
		if v.Type == want {
			return true
		}
	}
	return false
}
