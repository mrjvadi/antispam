package nsfwscanner

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// enforcementplan_test.go covers resolveNSFWEnforcementPlan (2026-08-29,
// "بعد تمامی قفل ها اکشن رو دارن" — every lock should have the delete/
// warn/mute/ban action picker): nsfw-scanner used to always publish
// delete+mute(24h) unconditionally, ignoring Policies["content.nsfw"]
// entirely, unlike every Rule-Engine/structural lock.

func TestResolveNSFWEnforcementPlan_NoPolicyKeepsHistoricalDefault(t *testing.T) {
	plan := resolveNSFWEnforcementPlan(groupsettings.Settings{})
	if !plan.doDelete {
		t.Error("doDelete = false, want true (unchanged default)")
	}
	if !plan.hasPunitiveAction || plan.action != models.ActionMute || plan.durationSecs != nsfwDefaultMuteSecs {
		t.Errorf("plan = %+v, want mute for %ds (the historical default)", plan, nsfwDefaultMuteSecs)
	}
}

func TestResolveNSFWEnforcementPlan_DisabledPolicyKeepsHistoricalDefault(t *testing.T) {
	settings := groupsettings.Settings{Policies: map[models.PolicyKey]models.PolicySpec{
		"content.nsfw": {Enabled: false, Action: models.PolicyActionBan},
	}}
	plan := resolveNSFWEnforcementPlan(settings)
	if !plan.doDelete || !plan.hasPunitiveAction || plan.action != models.ActionMute {
		t.Errorf("a disabled policy spec must be treated as no policy at all: plan = %+v", plan)
	}
}

func TestResolveNSFWEnforcementPlan_ConfiguredActionOverridesDefault(t *testing.T) {
	tests := []struct {
		name       string
		spec       models.PolicySpec
		wantDelete bool
		wantAction models.ActionType
		wantHas    bool
	}{
		{
			"warn + delete", models.PolicySpec{Enabled: true, Action: models.PolicyActionWarn, Delete: true, Duration: 0},
			true, models.ActionWarn, true,
		},
		{
			"ban, no delete", models.PolicySpec{Enabled: true, Action: models.PolicyActionBan, Delete: false},
			false, models.ActionBan, true,
		},
		{
			"mute with a custom duration", models.PolicySpec{Enabled: true, Action: models.PolicyActionMute, Delete: true, Duration: 3600},
			true, models.ActionMute, true,
		},
		{
			"delete-only action + Delete flag: no duplicate punitive publish", models.PolicySpec{Enabled: true, Action: models.PolicyActionDeleteOnly, Delete: true},
			true, "", false,
		},
		{
			"notify-only: delete, but no punitive action at all", models.PolicySpec{Enabled: true, Action: models.PolicyActionNotify, Delete: true},
			true, "", false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			settings := groupsettings.Settings{Policies: map[models.PolicyKey]models.PolicySpec{"content.nsfw": tt.spec}}
			plan := resolveNSFWEnforcementPlan(settings)
			if plan.doDelete != tt.wantDelete {
				t.Errorf("doDelete = %v, want %v", plan.doDelete, tt.wantDelete)
			}
			if plan.hasPunitiveAction != tt.wantHas {
				t.Fatalf("hasPunitiveAction = %v, want %v (plan: %+v)", plan.hasPunitiveAction, tt.wantHas, plan)
			}
			if tt.wantHas && plan.action != tt.wantAction {
				t.Errorf("action = %q, want %q", plan.action, tt.wantAction)
			}
			if tt.wantHas && plan.durationSecs != tt.spec.Duration {
				t.Errorf("durationSecs = %d, want %d", plan.durationSecs, tt.spec.Duration)
			}
		})
	}
}
