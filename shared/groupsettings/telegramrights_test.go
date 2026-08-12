package groupsettings

import "testing"

func TestPermissionsFromTelegramRights_NoRightsIsZero(t *testing.T) {
	if got := PermissionsFromTelegramRights(TelegramAdminRights{}); got != 0 {
		t.Fatalf("no rights = %d, want 0", got)
	}
}

func TestPermissionsFromTelegramRights_EachRightMapsToItsOwnBits(t *testing.T) {
	cases := []struct {
		name   string
		rights TelegramAdminRights
		want   int
	}{
		{"CanRestrictMembers", TelegramAdminRights{CanRestrictMembers: true}, PermBan | PermMute | PermWarn},
		{"CanDeleteMessages", TelegramAdminRights{CanDeleteMessages: true}, PermDelete},
		{"CanChangeInfo", TelegramAdminRights{CanChangeInfo: true}, PermConfig | PermManageLocks | PermManageWelcome | PermManageRules | PermRestoreConfig | PermManageGlobalLists | PermEmergencyMode},
		{"CanPromoteMembers", TelegramAdminRights{CanPromoteMembers: true}, PermManageAdmins},
		{"CanPinMessages", TelegramAdminRights{CanPinMessages: true}, PermPin},
		{"CanManageChat", TelegramAdminRights{CanManageChat: true}, PermViewAudit | PermManageGroupIntelligence},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := PermissionsFromTelegramRights(c.rights); got != c.want {
				t.Fatalf("%s: got %d, want %d", c.name, got, c.want)
			}
		})
	}
}

func TestPermissionsFromTelegramRights_AllRightsUnionsEveryBit(t *testing.T) {
	all := TelegramAdminRights{
		CanDeleteMessages:  true,
		CanRestrictMembers: true,
		CanPromoteMembers:  true,
		CanChangeInfo:      true,
		CanPinMessages:     true,
		CanManageChat:      true,
	}
	got := PermissionsFromTelegramRights(all)
	// Every bit granted by full Telegram rights must be a subset of
	// FullPermissions — the derived mapping must never exceed what the
	// creator's own catch-all constant defines.
	if got&^FullPermissions != 0 {
		t.Fatalf("PermissionsFromTelegramRights(all rights) = %d includes bits outside FullPermissions (%d)", got, FullPermissions)
	}
	if got == 0 {
		t.Fatal("PermissionsFromTelegramRights(all rights) must not be zero")
	}
}

func TestFullPermissions_IncludesEveryDefinedBit(t *testing.T) {
	bits := []int{
		PermBan, PermMute, PermDelete, PermWarn, PermConfig,
		PermManageLocks, PermManageAdmins, PermManageWelcome, PermPin, PermManageRules,
		PermViewAudit, PermEmergencyMode, PermManageGlobalLists, PermRestoreConfig,
		PermManageGroupIntelligence,
	}
	for _, b := range bits {
		if FullPermissions&b != b {
			t.Errorf("FullPermissions is missing bit %d", b)
		}
	}
}
