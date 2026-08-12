package botregistry

import "testing"

// TestDeriveVisibilityMode_StaleAlwaysUnknown locks down plan 011 §4.3's own
// explicit rule: whatever botIsAdmin/canReadAllGroupMessages last recorded,
// a stale fact must resolve to "unknown", never a guess based on old data.
func TestDeriveVisibilityMode_StaleAlwaysUnknown(t *testing.T) {
	cases := []struct {
		name                    string
		botIsAdmin              bool
		canReadAllGroupMessages bool
	}{
		{"admin+privacy-disabled but stale", true, true},
		{"admin but stale", true, false},
		{"privacy-disabled but stale", false, true},
		{"neither, stale", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := DeriveVisibilityMode(c.botIsAdmin, c.canReadAllGroupMessages, false)
			if got != VisibilityModeUnknown {
				t.Errorf("DeriveVisibilityMode(%v, %v, fresh=false) = %q, want %q",
					c.botIsAdmin, c.canReadAllGroupMessages, got, VisibilityModeUnknown)
			}
		})
	}
}

// TestDeriveVisibilityMode_AdminAlwaysWinsOverPrivacy locks down that a
// group-admin bot is "admin_full" regardless of its own can_read_all_group_
// messages value — Telegram delivers every message to an admin bot
// independent of the Group Privacy setting (verified against GramIO's and
// aiogram's getMe/User docs — see plan 051's CHANGELOG entry for the exact
// sources cross-referenced).
func TestDeriveVisibilityMode_AdminAlwaysWinsOverPrivacy(t *testing.T) {
	if got := DeriveVisibilityMode(true, true, true); got != VisibilityModeAdminFull {
		t.Errorf("admin+privacy-disabled = %q, want %q", got, VisibilityModeAdminFull)
	}
	if got := DeriveVisibilityMode(true, false, true); got != VisibilityModeAdminFull {
		t.Errorf("admin+privacy-limited = %q, want %q (admin bypasses privacy mode)", got, VisibilityModeAdminFull)
	}
}

func TestDeriveVisibilityMode_NonAdminFollowsPrivacySetting(t *testing.T) {
	if got := DeriveVisibilityMode(false, true, true); got != VisibilityModePrivacyDisabled {
		t.Errorf("non-admin+privacy-disabled = %q, want %q", got, VisibilityModePrivacyDisabled)
	}
	if got := DeriveVisibilityMode(false, false, true); got != VisibilityModePrivacyLimited {
		t.Errorf("non-admin+privacy-enabled = %q, want %q", got, VisibilityModePrivacyLimited)
	}
}
