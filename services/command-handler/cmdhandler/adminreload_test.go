package cmdhandler

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

// adminreload_test.go covers plan 081's /reloadadmins — permissionsForChatAdmin
// is the third independent copy of the exact creator/regular-admin branch
// events-manager's permissionsForPromotion and action-worker's
// permissionsForReconciledAdmin already have their own direct tests for
// (plan 074); same coverage here since it's a separate Go module.

func TestPermissionsForChatAdmin_Creator(t *testing.T) {
	got := permissionsForChatAdmin(chatAdmin{Status: "creator"})
	if got != groupsettings.FullPermissions {
		t.Fatalf("creator permissions = %d, want FullPermissions (%d)", got, groupsettings.FullPermissions)
	}
}

func TestPermissionsForChatAdmin_RegularAdminUsesRealRights(t *testing.T) {
	got := permissionsForChatAdmin(chatAdmin{
		Status: "administrator", CanChangeInfo: true, CanPinMessages: true,
	})
	if got&groupsettings.PermManageLocks == 0 {
		t.Fatal("an admin with can_change_info must be able to open /panel (PermManageLocks)")
	}
	if got&groupsettings.PermPin == 0 {
		t.Fatal("can_pin_messages must map to PermPin")
	}
	if got&groupsettings.PermManageAdmins != 0 {
		t.Fatal("an admin with no can_promote_members must not get PermManageAdmins")
	}
}

func TestPermissionsForChatAdmin_NoRightsIsZero(t *testing.T) {
	got := permissionsForChatAdmin(chatAdmin{Status: "administrator"})
	if got != 0 {
		t.Fatalf("no rights at all = %d, want 0", got)
	}
}
