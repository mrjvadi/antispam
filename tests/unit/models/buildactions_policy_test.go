package models_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// buildactions_policy_test.go covers plan 026 (Plan 019 Migration Plan
// Phase A): BuildActionsFromViolations's new policies parameter. Every
// case here pins the "unconditional fallback to today's severity ladder"
// guarantee — the actual regression proof that this addition doesn't
// change existing behavior lives in the full existing test suite passing
// unmodified (see plan 026's own Verify step 3), but these cases exercise
// the new branch directly.

func baseEvent() models.TextEvent {
	return models.TextEvent{ChatID: -100123, UserID: 456, MessageID: 789}
}

// TestBuildActionsFromViolations_EmptyPolicyKeyDeletesOnly: a violation
// carrying no PolicyKey can never match a configured policy, so it takes
// the default — which since 2026-08-22 is a plain delete. It must not pick
// up an unrelated key's punishment, and it must not escalate on its own.
func TestBuildActionsFromViolations_EmptyPolicyKeyDeletesOnly(t *testing.T) {
	v := models.Violation{Type: "spam", Detail: "d", Severity: 2} // PolicyKey unset
	actions := models.BuildActionsFromViolations(locale.DefaultLang, baseEvent(), []models.Violation{v}, map[models.PolicyKey]models.PolicySpec{
		"some.other.key": {Enabled: true, Action: models.PolicyActionBan},
	})
	if len(actions) != 1 {
		t.Fatalf("got %d actions, want 1 (delete only): %v", len(actions), actions)
	}
	if actions[0].Action != models.ActionDelete {
		t.Errorf("actions = %v, want [delete]", actions)
	}
}

func TestBuildActionsFromViolations_PolicyKeyWithNoMatchingEntryFallsBack(t *testing.T) {
	v := models.Violation{Type: "spam", Detail: "d", Severity: 3, PolicyKey: "media.photo"}
	actions := models.BuildActionsFromViolations(locale.DefaultLang, baseEvent(), []models.Violation{v}, map[models.PolicyKey]models.PolicySpec{
		"some.other.key": {Enabled: true, Action: models.PolicyActionWarn},
	})
	// 2026-08-22: no severity escalates on its own any more. What used to
	// be an ActionGlobalBan — a ban across every group this bot serves,
	// issued with no admin involvement — is now a plain delete.
	if len(actions) != 1 || actions[0].Action != models.ActionDelete {
		t.Fatalf("actions = %v, want delete only when the PolicyKey matches nothing", actions)
	}
}

func TestBuildActionsFromViolations_DisabledPolicyFallsBack(t *testing.T) {
	v := models.Violation{Type: "spam", Detail: "d", Severity: 1, PolicyKey: "media.photo"}
	actions := models.BuildActionsFromViolations(locale.DefaultLang, baseEvent(), []models.Violation{v}, map[models.PolicyKey]models.PolicySpec{
		"media.photo": {Enabled: false, Action: models.PolicyActionBan},
	})
	// No auto-notice for a warn since 2026-08-21: an automated warn's
	// user-facing text has to state the running count ("2/3"), which
	// only exists once action-worker records the warn, so action-worker
	// sends it (applyAutomatedWarn) instead of this function.
	if len(actions) != 1 || actions[0].Action != models.ActionDelete {
		t.Fatalf("actions = %v, want delete only, since the policy is disabled", actions)
	}
}

func TestBuildActionsFromViolations_NilPoliciesMapFallsBack(t *testing.T) {
	v := models.Violation{Type: "spam", Detail: "d", Severity: 1, PolicyKey: "media.photo"}
	actions := models.BuildActionsFromViolations(locale.DefaultLang, baseEvent(), []models.Violation{v}, nil)
	if len(actions) != 1 || actions[0].Action != models.ActionDelete {
		t.Fatalf("actions = %v, want delete only with a nil policies map", actions)
	}
}

func TestBuildActionsFromViolations_EnabledPolicyUsed(t *testing.T) {
	v := models.Violation{Type: "spam", Detail: "d", Severity: 1, PolicyKey: "media.photo"} // severity 1 would normally mean delete+warn
	actions := models.BuildActionsFromViolations(locale.DefaultLang, baseEvent(), []models.Violation{v}, map[models.PolicyKey]models.PolicySpec{
		"media.photo": {Enabled: true, Action: models.PolicyActionMute, Duration: 600},
	})
	if len(actions) != 2 {
		t.Fatalf("got %d actions, want 2 (policy has Delete:false, Action:mute, plus its auto-notice)", len(actions))
	}
	if actions[0].Action != models.ActionMute {
		t.Errorf("Action = %q, want mute (from the policy, not severity-1's delete+warn)", actions[0].Action)
	}
	if actions[0].Duration != 600 {
		t.Errorf("Duration = %d, want 600 (from the policy)", actions[0].Duration)
	}
}

func TestBuildActionsFromViolations_PolicyDeleteIndependentOfAction(t *testing.T) {
	v := models.Violation{Type: "spam", Detail: "d", Severity: 1, PolicyKey: "media.photo"}
	actions := models.BuildActionsFromViolations(locale.DefaultLang, baseEvent(), []models.Violation{v}, map[models.PolicyKey]models.PolicySpec{
		"media.photo": {Enabled: true, Action: models.PolicyActionMute, Duration: 600, Delete: true},
	})
	if len(actions) != 3 {
		t.Fatalf("got %d actions, want 3 (delete + mute, independent flags, plus the mute's auto-notice)", len(actions))
	}
	if actions[0].Action != models.ActionDelete {
		t.Errorf("actions[0].Action = %q, want delete (Delete:true adds it first)", actions[0].Action)
	}
	if actions[1].Action != models.ActionMute {
		t.Errorf("actions[1].Action = %q, want mute (from Action)", actions[1].Action)
	}
}

func TestBuildActionsFromViolations_PolicyOffProducesDeleteOnlyIfRequested(t *testing.T) {
	// Action:off + Delete:true means "just delete, no punitive action" —
	// a real, meaningful configuration (e.g. a soft content filter).
	v := models.Violation{Type: "spam", Detail: "d", Severity: 3, PolicyKey: "media.photo"}
	actions := models.BuildActionsFromViolations(locale.DefaultLang, baseEvent(), []models.Violation{v}, map[models.PolicyKey]models.PolicySpec{
		"media.photo": {Enabled: true, Action: models.PolicyActionOff, Delete: true},
	})
	if len(actions) != 1 || actions[0].Action != models.ActionDelete {
		t.Fatalf("actions = %v, want exactly [delete]", actions)
	}
}

func TestBuildActionsFromViolations_PolicyOffNoDeleteProducesNoActions(t *testing.T) {
	v := models.Violation{Type: "spam", Detail: "d", Severity: 3, PolicyKey: "media.photo"}
	actions := models.BuildActionsFromViolations(locale.DefaultLang, baseEvent(), []models.Violation{v}, map[models.PolicyKey]models.PolicySpec{
		"media.photo": {Enabled: true, Action: models.PolicyActionOff, Delete: false},
	})
	if len(actions) != 0 {
		t.Fatalf("actions = %v, want none (Action:off, Delete:false is a fully inert policy)", actions)
	}
}
