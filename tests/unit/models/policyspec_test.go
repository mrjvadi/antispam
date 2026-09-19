package models_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestPolicyAction_ToActionType(t *testing.T) {
	cases := []struct {
		action   models.PolicyAction
		wantType models.ActionType
		wantOK   bool
	}{
		{models.PolicyActionDeleteOnly, models.ActionDelete, true},
		{models.PolicyActionMute, models.ActionMute, true},
		{models.PolicyActionKick, models.ActionKick, true},
		{models.PolicyActionBan, models.ActionBan, true},
		{models.PolicyActionWarn, models.ActionWarn, true},
		{models.PolicyActionOff, "", false},
		{models.PolicyActionNotify, "", false},
		{models.PolicyAction("unknown_future_action"), "", false},
	}
	for _, c := range cases {
		t.Run(string(c.action), func(t *testing.T) {
			got, ok := c.action.ToActionType()
			if ok != c.wantOK {
				t.Fatalf("ToActionType() ok = %v, want %v", ok, c.wantOK)
			}
			if got != c.wantType {
				t.Errorf("ToActionType() = %q, want %q", got, c.wantType)
			}
		})
	}
}
