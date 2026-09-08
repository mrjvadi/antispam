package actionworker

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestCheckAntiBetrayal_SkipsAutomatedAndIrrelevantActions proves the
// early-exit guards run before ever touching w.settings/w.store — a bare
// Worker{} (both nil) must not panic for exactly the request shapes that
// must never count toward Anti-Betrayal: an automated action (ActorID==0,
// e.g. the Rule Engine/severity ladder/warn escalation, none of which have
// a human admin to demote) and a non-Ban/Mute action from a real admin.
func TestCheckAntiBetrayal_SkipsAutomatedAndIrrelevantActions(t *testing.T) {
	w := &Worker{}
	ctx := context.Background()

	// Automated ban (no human actor) — must never reach w.settings.
	w.checkAntiBetrayal(ctx, models.ActionRequest{GroupID: 1, UserID: 2, Action: models.ActionBan, ActorID: 0})

	// Admin-issued action, but not Ban/Mute — must never reach w.settings.
	w.checkAntiBetrayal(ctx, models.ActionRequest{GroupID: 1, UserID: 2, Action: models.ActionKick, ActorID: 99})

	// Neither call above should have panicked (nil w.settings/w.store) —
	// reaching this line is the assertion.
}

// TestShouldDemoteForAntiBetrayal_FiresExactlyAtThreshold guards the exact
// boundary plan 090 requires: an admin's Nth ban/mute (N == maxActions)
// must NOT demote them — the verbatim spec is "restricts MORE members than
// the threshold" — only the (N+1)th does, and only that one call, not
// every call after it for the rest of the window.
func TestShouldDemoteForAntiBetrayal_FiresExactlyAtThreshold(t *testing.T) {
	const maxActions = 8

	cases := []struct {
		count int64
		want  bool
		name  string
	}{
		{count: 1, want: false, name: "well under the threshold"},
		{count: 7, want: false, name: "one action before the threshold"},
		{count: 8, want: false, name: "exactly at the threshold — still allowed"},
		{count: 9, want: true, name: "one action past the threshold — demote"},
		{count: 10, want: false, name: "two actions past — already demoted once, must not fire again"},
		{count: 11, want: false, name: "three actions past — still must not re-fire"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := shouldDemoteForAntiBetrayal(c.count, maxActions)
			if got != c.want {
				t.Errorf("shouldDemoteForAntiBetrayal(%d, %d) = %v, want %v", c.count, maxActions, got, c.want)
			}
		})
	}
}

// TestShouldDemoteForAntiBetrayal_ScalesWithConfiguredThreshold proves the
// boundary is relative to whatever maxActions a group configured, not a
// hardcoded 8 — the observed DigiAnti default is 8, but this must work for
// any owner-configured value.
func TestShouldDemoteForAntiBetrayal_ScalesWithConfiguredThreshold(t *testing.T) {
	for _, maxActions := range []int{1, 3, 8, 20} {
		if shouldDemoteForAntiBetrayal(int64(maxActions), maxActions) {
			t.Errorf("maxActions=%d: count==maxActions must not demote", maxActions)
		}
		if !shouldDemoteForAntiBetrayal(int64(maxActions)+1, maxActions) {
			t.Errorf("maxActions=%d: count==maxActions+1 must demote", maxActions)
		}
	}
}
