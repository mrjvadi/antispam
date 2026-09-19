package models_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// no_auto_ban_test.go pins the 2026-08-22 rule: the bot never restricts or
// removes anyone on its own. "کاربر نیازی نیست بن بشه و این اصلا نباید اتفاق
// بیفته مگر خود ادمین ها تنظیم بن بهش بدن."
//
// Before this, an unconfigured group escalated by itself — severity 2 muted
// for an hour and severity 3 issued an ActionGlobalBan, a ban across every
// group the bot serves, that no admin had asked for.

// TestUnconfiguredLockOnlyDeletes is the headline guarantee.
func TestUnconfiguredLockOnlyDeletes(t *testing.T) {
	ev := models.TextEvent{ChatID: -100123, UserID: 456, MessageID: 789}
	for _, severity := range []int{1, 2, 3} {
		v := models.Violation{Type: "content.link", Rule: "link_spam", Severity: severity, Detail: "x"}
		actions := models.BuildActionsFromViolations(locale.Fa, ev, []models.Violation{v}, nil)
		if len(actions) != 1 {
			t.Fatalf("severity %d produced %d actions, want exactly 1 (delete): %+v",
				severity, len(actions), actions)
		}
		if actions[0].Action != models.ActionDelete {
			t.Errorf("severity %d produced %q, want %q — an unconfigured lock must "+
				"remove the message and nothing else",
				severity, actions[0].Action, models.ActionDelete)
		}
	}
}

// TestNoSeverityEverProducesABan is the same guarantee stated as the thing
// that must never happen, so a future change that reintroduces an automatic
// punishment fails here regardless of which severity it hangs it on.
func TestNoSeverityEverProducesABan(t *testing.T) {
	ev := models.TextEvent{ChatID: -100123, UserID: 456, MessageID: 789}
	forbidden := map[models.ActionType]bool{
		models.ActionBan:       true,
		models.ActionGlobalBan: true,
		models.ActionKick:      true,
		models.ActionMute:      true,
	}
	for _, severity := range []int{1, 2, 3, 4, 99} {
		v := models.Violation{Type: "content.link", Rule: "r", Severity: severity, Detail: "x"}
		for _, a := range models.BuildActionsFromViolations(locale.Fa, ev, []models.Violation{v}, nil) {
			if forbidden[a.Action] {
				t.Errorf("severity %d produced %q with no policy configured — "+
					"only a group's own admins may choose to restrict someone",
					severity, a.Action)
			}
		}
	}
}

// TestConfiguredPolicyStillApplies — the default must not be so safe that an
// admin who explicitly asks for a ban does not get one.
func TestConfiguredPolicyStillApplies(t *testing.T) {
	ev := models.TextEvent{ChatID: -100123, UserID: 456, MessageID: 789}
	v := models.Violation{Type: "content.link", Rule: "r", Severity: 1, PolicyKey: "content.link", Detail: "x"}
	policies := map[models.PolicyKey]models.PolicySpec{
		"content.link": {Enabled: true, Delete: true, Action: models.PolicyActionBan},
	}
	var banned bool
	for _, a := range models.BuildActionsFromViolations(locale.Fa, ev, []models.Violation{v}, policies) {
		if a.Action == models.ActionBan {
			banned = true
		}
	}
	if !banned {
		t.Error("an explicitly configured ban policy did not ban — the safe default " +
			"must not override an admin's own decision")
	}
}

// TestWarnLimitDefaultsToMute covers the other half of the request: reaching
// the warn limit must not ban either.
func TestWarnLimitDefaultsToMute(t *testing.T) {
	// Zero value: a group that has never configured this.
	action, secs := groupsettings.Settings{}.EffectiveWarnLimitAction()
	if action != models.PolicyActionMute {
		t.Errorf("unconfigured warn-limit action = %q, want %q", action, models.PolicyActionMute)
	}
	if secs <= 0 {
		t.Errorf("warn-limit duration = %d, want a positive default", secs)
	}

	// A corrupt/unknown stored value must also fall back to mute, never ban.
	action, _ = groupsettings.Settings{WarnLimitAction: "nonsense"}.EffectiveWarnLimitAction()
	if action != models.PolicyActionMute {
		t.Errorf("unrecognised warn-limit action resolved to %q, want %q — a corrupt "+
			"settings document must never escalate a group into banning people",
			action, models.PolicyActionMute)
	}

	// An explicit ban is still honoured.
	action, _ = groupsettings.Settings{WarnLimitAction: models.PolicyActionBan}.EffectiveWarnLimitAction()
	if action != models.PolicyActionBan {
		t.Errorf("explicit ban resolved to %q, want %q", action, models.PolicyActionBan)
	}
}

// TestAppVersionBumped — existing groups only pick up the new
// WarnLimitAction field through the settings self-heal, which is keyed on
// CurrentAppVersion. Without a bump they stay on the old ban-by-default
// behaviour forever, which is the whole thing being fixed.
func TestAppVersionBumped(t *testing.T) {
	if groupsettings.CurrentAppVersion < 6 {
		t.Errorf("CurrentAppVersion = %d, want >= 6 — adding WarnLimitAction without "+
			"bumping it leaves existing groups on the old ban-by-default behaviour",
			groupsettings.CurrentAppVersion)
	}
}
