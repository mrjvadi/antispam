package eventsmanager

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestPermissionsForPromotion_Creator covers plan 074's fix: a creator
// (Telegram's "creator" status carries no individual can_* rights fields
// at all) must get every permission bit this project defines, not the
// zero-value that PermissionsFromTelegramRights would derive from an
// all-false rights struct.
func TestPermissionsForPromotion_Creator(t *testing.T) {
	got := permissionsForPromotion(models.ChatActionEvent{IsCreator: true})
	if got != groupsettings.FullPermissions {
		t.Fatalf("creator permissions = %d, want FullPermissions (%d)", got, groupsettings.FullPermissions)
	}
}

// TestPermissionsForPromotion_RegularAdminUsesRealRights is the direct
// regression test for the bug this plan fixes: a regular administrator
// promoted with real Telegram rights must get more than the old hardcoded
// Ban+Mute+Delete default — specifically, enough to actually open /panel
// (PermManageLocks).
func TestPermissionsForPromotion_RegularAdminUsesRealRights(t *testing.T) {
	event := models.ChatActionEvent{
		IsCreator:      false,
		CanChangeInfo:  true, // Telegram's real right, if actually granted
		CanPinMessages: true,
	}
	got := permissionsForPromotion(event)

	if got&groupsettings.PermManageLocks == 0 {
		t.Fatal("a real admin with can_change_info must be able to open /panel (PermManageLocks) — this is the exact bug plan 074 fixes")
	}
	if got&groupsettings.PermPin == 0 {
		t.Fatal("can_pin_messages must map to PermPin")
	}
	if got&groupsettings.PermManageAdmins != 0 {
		t.Fatal("an admin with no can_promote_members must not get PermManageAdmins")
	}
}

// TestPermissionsForPromotion_NoRightsIsZero proves this isn't a silent
// upgrade to full access for every promotion — an admin whose Telegram
// rights genuinely carry nothing (a degenerate/misconfigured case) gets
// nothing, matching PermissionsFromTelegramRights' own zero-value
// behavior exactly.
func TestPermissionsForPromotion_NoRightsIsZero(t *testing.T) {
	got := permissionsForPromotion(models.ChatActionEvent{IsCreator: false})
	if got != 0 {
		t.Fatalf("no rights at all = %d, want 0", got)
	}
}
