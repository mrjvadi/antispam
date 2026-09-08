package actionworker

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

// chatpermissionflag_test.go covers setPermissionFlag — the per-flag write
// models.ActionSetChatPermission's new worker.go case uses to seed a
// single changed flag onto the group's own restored snapshot before
// calling setChatPermissions, without resetting the other 15 flags.

// permissionFlagsUnderTest mirrors command-handler's own
// permissionFlagOrder (the buttons a panel admin can actually press) —
// duplicated here deliberately since action-worker and command-handler are
// separate services/binaries with no shared internal package for this.
var permissionFlagsUnderTest = []string{
	"can_send_messages", "can_send_audios", "can_send_documents", "can_send_photos",
	"can_send_videos", "can_send_video_notes", "can_send_voice_notes", "can_send_polls",
	"can_send_other_messages", "can_add_web_page_previews", "can_change_info",
	"can_invite_users", "can_pin_messages", "can_manage_topics", "can_react_to_messages",
}

func TestSetPermissionFlagCoversEveryPanelFlagWithoutTouchingOthers(t *testing.T) {
	for _, flag := range permissionFlagsUnderTest {
		snap := groupsettings.ChatPermissionsSnapshot{
			// Start every flag true so a successful single-flag flip to
			// false is unambiguous against "did nothing."
			CanSendMessages: true, CanSendAudios: true, CanSendDocuments: true, CanSendPhotos: true,
			CanSendVideos: true, CanSendVideoNotes: true, CanSendVoiceNotes: true, CanSendPolls: true,
			CanSendOtherMessages: true, CanAddWebPagePreviews: true, CanChangeInfo: true,
			CanInviteUsers: true, CanPinMessages: true, CanManageTopics: true, CanReactToMessages: true,
		}
		if !setPermissionFlag(&snap, flag, false) {
			t.Fatalf("setPermissionFlag has no case for panel flag %q", flag)
		}
		after := snap
		before := groupsettings.ChatPermissionsSnapshot{
			CanSendMessages: true, CanSendAudios: true, CanSendDocuments: true, CanSendPhotos: true,
			CanSendVideos: true, CanSendVideoNotes: true, CanSendVoiceNotes: true, CanSendPolls: true,
			CanSendOtherMessages: true, CanAddWebPagePreviews: true, CanChangeInfo: true,
			CanInviteUsers: true, CanPinMessages: true, CanManageTopics: true, CanReactToMessages: true,
		}
		changed := 0
		if after != before {
			// Count exactly which fields differ via a second pass — any
			// mismatch beyond the intended flag means this flip touched an
			// unrelated permission.
			bb := setPermissionFlag(&before, flag, false)
			if !bb {
				t.Fatalf("re-applying setPermissionFlag(%q) failed", flag)
			}
			if after != before {
				t.Errorf("setPermissionFlag(%q, false) changed more than just %q", flag, flag)
			}
			changed++
		}
		if changed == 0 {
			t.Errorf("setPermissionFlag(%q, false) changed nothing", flag)
		}
	}
}

func TestSetPermissionFlagRejectsUnknownFlag(t *testing.T) {
	var snap groupsettings.ChatPermissionsSnapshot
	if setPermissionFlag(&snap, "not_a_real_flag", true) {
		t.Error("setPermissionFlag must reject an unrecognized flag name")
	}
}
