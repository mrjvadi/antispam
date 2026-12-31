package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// paneladvpermissions.go makes «اختیارات گروه» a real per-flag control
// instead of the read-only permFlagLines snapshot (paneladvanced.go).
//
// The Telegram write side already exists in full — action-worker's
// telegramClient.setChatPermissions and restorePermissionsFor
// (services/action-worker/actionworker/worker.go), used today by
// ActionLockGroup/ActionReopenGroup to set ALL 16 flags at once. There was
// no per-flag equivalent, only whole-group open/close, so this adds one:
// models.ActionSetChatPermission (shared/models/models.go) carries exactly
// which flag and value to change, and action-worker's new case seeds the
// other 15 flags from the group's own last-captured snapshot
// (restorePermissionsFor — the exact lookup ActionReopenGroup already
// uses) before calling the same setChatPermissions client method, so a
// single-flag change never resets the rest of the group's permissions.
//
// permissionFlagOrder lists the same 15 flags permFlagLines already
// renders (CanEditTag is the one ChatPermissionsSnapshot field neither
// screen shows — left out of both for now rather than adding a new locale
// label with no read-side precedent to match).
var permissionFlagOrder = []struct{ Flag, LabelKey string }{
	{"can_send_messages", "cmd.panel_adv_perm_send_messages"},
	{"can_send_audios", "cmd.panel_adv_perm_send_audios"},
	{"can_send_documents", "cmd.panel_adv_perm_send_documents"},
	{"can_send_photos", "cmd.panel_adv_perm_send_photos"},
	{"can_send_videos", "cmd.panel_adv_perm_send_videos"},
	{"can_send_video_notes", "cmd.panel_adv_perm_send_video_notes"},
	{"can_send_voice_notes", "cmd.panel_adv_perm_send_voice_notes"},
	{"can_send_polls", "cmd.panel_adv_perm_send_polls"},
	{"can_send_other_messages", "cmd.panel_adv_perm_send_other"},
	{"can_add_web_page_previews", "cmd.panel_adv_perm_web_preview"},
	{"can_change_info", "cmd.panel_adv_perm_change_info"},
	{"can_invite_users", "cmd.panel_adv_perm_invite_users"},
	{"can_pin_messages", "cmd.panel_adv_perm_pin_messages"},
	{"can_manage_topics", "cmd.panel_adv_perm_manage_topics"},
	{"can_react_to_messages", "cmd.panel_adv_perm_react_messages"},
}

// permissionFlagPtr returns a pointer to the one field of snap named by
// flag — the exact JSON-tag-shaped names permFlagLines/permissionFlagOrder
// already use — serving as both getter (deref) and setter (assign through
// it) so there is exactly one flag-name switch in this package, not two.
// nil for an unrecognized flag.
func permissionFlagPtr(snap *groupsettings.ChatPermissionsSnapshot, flag string) *bool {
	switch flag {
	case "can_send_messages":
		return &snap.CanSendMessages
	case "can_send_audios":
		return &snap.CanSendAudios
	case "can_send_documents":
		return &snap.CanSendDocuments
	case "can_send_photos":
		return &snap.CanSendPhotos
	case "can_send_videos":
		return &snap.CanSendVideos
	case "can_send_video_notes":
		return &snap.CanSendVideoNotes
	case "can_send_voice_notes":
		return &snap.CanSendVoiceNotes
	case "can_send_polls":
		return &snap.CanSendPolls
	case "can_send_other_messages":
		return &snap.CanSendOtherMessages
	case "can_add_web_page_previews":
		return &snap.CanAddWebPagePreviews
	case "can_change_info":
		return &snap.CanChangeInfo
	case "can_invite_users":
		return &snap.CanInviteUsers
	case "can_pin_messages":
		return &snap.CanPinMessages
	case "can_manage_topics":
		return &snap.CanManageTopics
	case "can_react_to_messages":
		return &snap.CanReactToMessages
	default:
		return nil
	}
}

// refreshGroupPermissionsSnapshot is the fix for the real gap a live
// walkthrough found 2026-09-03: the screen below rendered ONLY off
// Settings.ChatStatus.Permissions, which only action-worker's
// chat_status_sweep (CHAT_STATUS_SWEEP_ENABLED, off by default) ever
// wrote — so for a fleet running with the sweep disabled, «اختیارات گروه»
// was empty forever with no way for an admin to trigger a check. Every
// screen open now tries one live getChatPermissions call (Redis-cached,
// see its own doc comment) and, on success, folds the result into the
// group's stored settings — the exact same source
// handleGroupPermissionsEditRoute's per-flag toggle already reads/writes —
// so the toggle grid and the underlying data are never out of sync. A
// failed live fetch (bot removed, network hiccup, Telegram outage) falls
// back to whatever snapshot is already stored, old sweep or a previous
// live fetch, exactly as before this fix.
func (h *Handler) refreshGroupPermissionsSnapshot(ctx context.Context, groupID int64, settings groupsettings.Settings) groupsettings.Settings {
	live, err := h.getChatPermissions(ctx, groupID)
	if err != nil || live == nil {
		return settings
	}
	if settings.ChatStatus != nil && settings.ChatStatus.Permissions != nil && *settings.ChatStatus.Permissions == *live {
		// Already fresh and unchanged — skip a needless settings write/
		// version bump on every screen open.
		return settings
	}
	after, err := h.settings.UpdateSettings(ctx, groupID, func(s *groupsettings.Settings) {
		if s.ChatStatus == nil {
			s.ChatStatus = &groupsettings.ChatStatus{}
		}
		s.ChatStatus.Permissions = live
	})
	if err != nil {
		h.log.Warn("panel: group permissions live refresh write failed", logger.Error(err), logger.Int64("group_id", groupID))
		return settings
	}
	return after.Settings
}

func (h *Handler) renderGroupPermissionsEditScreen(lang locale.Lang, settings groupsettings.Settings) (text, markup string) {
	var snap *groupsettings.ChatPermissionsSnapshot
	if settings.ChatStatus != nil {
		snap = settings.ChatStatus.Permissions
	}
	if snap == nil {
		// Neither a live fetch nor any past sweep has ever produced a
		// snapshot for this group (bot may not currently be a member/admin
		// here) — give the admin a way to try again instead of a dead end,
		// same callback route that already triggers a fresh live-fetch
		// attempt on open.
		body := locale.TPlain(lang, "cmd.panel_adv_info_group_permissions_unset")
		rows := [][]inlineButton{
			{{Text: locale.TPlain(lang, "cmd.panel_adv_refresh"), CallbackData: panelAdvInfoPrefix + "group_permissions"}},
		}
		rows = append(rows, advInfoBack(lang))
		return body, marshalKeyboard(rows)
	}

	body := locale.T(lang, "cmd.panel_adv_info_group_permissions", permFlagLines(lang, snap))
	rows := make([][]inlineButton, 0, len(permissionFlagOrder)/2+2)
	for i := 0; i < len(permissionFlagOrder); i += 2 {
		row := make([]inlineButton, 0, 2)
		for j := i; j < i+2 && j < len(permissionFlagOrder); j++ {
			f := permissionFlagOrder[j]
			on := *permissionFlagPtr(snap, f.Flag)
			row = append(row, inlineButton{
				Text:              locale.TPlain(lang, f.LabelKey),
				CallbackData:      panelAdvPermissionPrefix + f.Flag,
				Style:             toggleButtonStyle(on),
				IconCustomEmojiID: toggleIconCustomEmojiID(on),
			})
		}
		rows = append(rows, row)
	}
	rows = append(rows, advInfoBack(lang))
	return body, marshalKeyboard(rows)
}

// handleGroupPermissionsEditRoute flips one Telegram chat-permission flag:
// writes the group's own settings copy (so this screen and permFlagLines
// re-render correctly right away) and publishes models.ActionSetChatPermission
// so action-worker actually applies it via Telegram's setChatPermissions.
func (h *Handler) handleGroupPermissionsEditRoute(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, data string) (text, markup, toast string, handled bool) {
	flag := strings.TrimPrefix(data, panelAdvPermissionPrefix)
	probe := groupsettings.ChatPermissionsSnapshot{}
	if permissionFlagPtr(&probe, flag) == nil {
		return "", "", "", false
	}

	before, err := h.settings.Get(ctx, targetGroupID)
	if err != nil {
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}
	if before.Settings.ChatStatus == nil || before.Settings.ChatStatus.Permissions == nil {
		return "", "", locale.TPlain(lang, "cmd.panel_adv_info_group_permissions_unset"), true
	}
	newValue := !*permissionFlagPtr(before.Settings.ChatStatus.Permissions, flag)

	after, err := h.settings.UpdateSettings(ctx, targetGroupID, func(s *groupsettings.Settings) {
		if s.ChatStatus == nil || s.ChatStatus.Permissions == nil {
			return
		}
		*permissionFlagPtr(s.ChatStatus.Permissions, flag) = newValue
	})
	if err != nil {
		h.log.Error("panel: group permission update failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: targetGroupID, ActorID: actorID,
		Action:   "settings_change:group_permission:" + flag,
		Reason:   fmt.Sprintf("panel: group permission %s -> %v", flag, newValue),
		Metadata: map[string]any{"flag": flag, "value": newValue, "version": after.Version, "source": "panel"},
	}); err != nil {
		return "", "", auditFailureText(lang), true
	}

	req := models.ActionRequest{
		GroupID: targetGroupID, ActorID: actorID, Action: models.ActionSetChatPermission,
		PermissionFlag: flag, PermissionValue: newValue,
		Reason: "panel: group_permissions " + flag,
	}
	h.publishBestEffort(ctx, req.ActionSubject(), req)

	text, markup = h.renderGroupPermissionsEditScreen(lang, after.Settings)
	return text, markup, locale.TPlain(lang, "cmd.panel_adv_perm_updated"), true
}
