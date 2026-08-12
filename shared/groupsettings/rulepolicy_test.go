package groupsettings

import (
	"reflect"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/mongostore"
)

// TestRulePolicy_RoundTripsThroughDocConversion covers plan 023 Step 1: a
// RulePolicy set on Settings must survive the doc<->Settings conversion
// unchanged (mirrors the established pattern for BanRevokeMessages and
// every other groupsettings field).
func TestRulePolicy_RoundTripsThroughDocConversion(t *testing.T) {
	original := &RulePolicy{
		EnabledBuiltinRules:    []string{"flood", "link"},
		ActiveRuleSetID:        "set-1",
		ActiveRuleSetVersion:   3,
		DisabledDynamicRuleIDs: []string{"group:-1001:ad-rule"},
		ShadowRuleIDs:          []string{"group:-1001:shadow-rule"},
		AIEnabled:              true,
		AIMode:                 "shadow",
		AIBudgetPerMinute:      100,
		ReviewThresholds:       map[string]float64{"spam": 0.7},
	}

	doc := rulePolicyToDoc(original)
	if doc == nil {
		t.Fatal("rulePolicyToDoc returned nil for a non-nil RulePolicy")
	}
	back := rulePolicyFromDoc(doc)
	if back == nil {
		t.Fatal("rulePolicyFromDoc returned nil for a non-nil RulePolicyDoc")
	}
	if !reflect.DeepEqual(original, back) {
		t.Errorf("round trip mismatch:\n  original = %+v\n  back     = %+v", original, back)
	}
}

func TestRulePolicy_NilStaysNilThroughConversion(t *testing.T) {
	if got := rulePolicyToDoc(nil); got != nil {
		t.Errorf("rulePolicyToDoc(nil) = %+v, want nil", got)
	}
	if got := rulePolicyFromDoc(nil); got != nil {
		t.Errorf("rulePolicyFromDoc(nil) = %+v, want nil", got)
	}
	if got := rulePolicyFromDoc((*mongostore.RulePolicyDoc)(nil)); got != nil {
		t.Errorf("rulePolicyFromDoc(typed nil) = %+v, want nil", got)
	}
}
