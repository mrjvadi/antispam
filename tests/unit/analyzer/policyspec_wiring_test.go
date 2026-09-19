package analyzer_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// policyspec_wiring_test.go covers plan 034 (Plan 019 Phase B, sub-step
// 2): AnalyzeWithSettings must actually thread settings.Policies into
// BuildActionsFromViolations, not the literal nil it passed before this
// plan — proven here by showing a configured PolicySpec for "forward.any"
// changes ForwardedRule's resulting action, using the exact same event on
// both sides of the comparison so the only variable is the policies map.

func forwardedEvent() models.TextEvent {
	return models.TextEvent{
		UpdateID: 1, MessageID: 100, ChatID: -100123, UserID: 999,
		Username: "testuser", Text: "check this out", Date: 1700000000,
		IsForwarded: true,
	}
}

func TestAnalyzeWithSettings_NoPolicyConfigured_UsesSeverityFallback(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})
	res, err := az.AnalyzeWithSettings(context.Background(), forwardedEvent(),
		groupsettings.Settings{AntiSpamEnabled: true, BlockForwarded: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// 2026-08-22: an unconfigured lock deletes and does nothing else.
	// Escalation is a per-group policy an admin sets, never a default.
	if len(res.Actions) != 1 || res.Actions[0].Action != models.ActionDelete {
		t.Fatalf("actions = %v, want delete only, with no policy configured", res.Actions)
	}
}

func TestAnalyzeWithSettings_ForwardAnyPolicyConfigured_OverridesSeverityFallback(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})
	res, err := az.AnalyzeWithSettings(context.Background(), forwardedEvent(), groupsettings.Settings{
		AntiSpamEnabled: true, BlockForwarded: true,
		Policies: map[models.PolicyKey]models.PolicySpec{
			"forward.any": {Enabled: true, Action: models.PolicyActionMute, Duration: 600},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Actions) != 2 {
		t.Fatalf("got %d actions, want 2 (policy has Delete:false, Action:mute, plus its auto-notice)", len(res.Actions))
	}
	if res.Actions[0].Action != models.ActionMute || res.Actions[0].Duration != 600 {
		t.Errorf("actions[0] = %+v, want mute with Duration=600 (from the policy, not severity-1's delete+warn)", res.Actions[0])
	}
}

func TestAnalyzeWithSettings_DisabledForwardAnyPolicy_FallsBackToSeverity(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})
	res, err := az.AnalyzeWithSettings(context.Background(), forwardedEvent(), groupsettings.Settings{
		AntiSpamEnabled: true, BlockForwarded: true,
		Policies: map[models.PolicyKey]models.PolicySpec{
			"forward.any": {Enabled: false, Action: models.PolicyActionBan},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Actions) != 1 || res.Actions[0].Action != models.ActionDelete {
		t.Fatalf("actions = %v, want delete only, since the policy is disabled", res.Actions)
	}
}
