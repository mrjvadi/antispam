package groupsettings

// TelegramAdminRights is the subset of Telegram's ChatMemberAdministrator
// object (verified against the current Bot API docs, not guessed) this
// project's permission model maps onto — the 6 group-relevant boolean
// rights fields (excludes can_be_edited, is_anonymous, can_manage_video_chats,
// can_invite_users, can_manage_topics, and the channel/story-only fields,
// none of which this project's own capability model has an equivalent
// for today).
type TelegramAdminRights struct {
	CanDeleteMessages  bool
	CanRestrictMembers bool
	CanPromoteMembers  bool
	CanChangeInfo      bool
	CanPinMessages     bool
	CanManageChat      bool
}

// PermissionsFromTelegramRights maps a real Telegram admin's own
// per-capability rights onto this project's internal permission bitmask
// (plan 074's fix). Telegram exposes ~6 relevant boolean rights; this
// project defines 15 named capabilities (prog.md §23) — the mapping is
// inherently many-to-one in places, decided once here rather than
// re-derived ad hoc at each of this function's two call sites
// (events-manager's live promotion handler, action-worker's periodic
// reconcile sweep):
//
//   - CanRestrictMembers -> Ban, Mute, Warn: Telegram's own single right
//     ("restrict, ban or unban chat members") already covers ban/mute:
//     Warn joins them since it's the same tier of "moderate a member,"
//     not a settings change.
//   - CanDeleteMessages -> Delete: a direct 1:1 match.
//   - CanChangeInfo -> Config, ManageLocks, ManageWelcome, ManageRules,
//     RestoreConfig, ManageGlobalLists, EmergencyMode: Telegram's own
//     description ("change the chat title, photo, and other settings")
//     is the closest and only fit for this whole cluster of
//     settings-shaped capabilities — Telegram has no finer-grained right
//     to split them on.
//   - CanPromoteMembers -> ManageAdmins: a direct 1:1 match.
//   - CanPinMessages -> Pin: a direct 1:1 match.
//   - CanManageChat -> ViewAudit, ManageGroupIntelligence: Telegram's own
//     description ("access the chat event log...") is a direct
//     conceptual match for audit-log access, and the closest available
//     right for the newer group-intelligence stats view.
func PermissionsFromTelegramRights(rights TelegramAdminRights) int {
	var p int
	if rights.CanRestrictMembers {
		p |= PermBan | PermMute | PermWarn
	}
	if rights.CanDeleteMessages {
		p |= PermDelete
	}
	if rights.CanChangeInfo {
		p |= PermConfig | PermManageLocks | PermManageWelcome | PermManageRules |
			PermRestoreConfig | PermManageGlobalLists | PermEmergencyMode
	}
	if rights.CanPromoteMembers {
		p |= PermManageAdmins
	}
	if rights.CanPinMessages {
		p |= PermPin
	}
	if rights.CanManageChat {
		p |= PermViewAudit | PermManageGroupIntelligence
	}
	return p
}

// FullPermissions is every permission bit this project currently defines
// — granted to a group's creator (plan 074), whose Telegram "creator"
// status carries no individual can_* rights fields at all (a creator
// implicitly has everything, unlike an "administrator" whose specific
// grants Telegram does report).
const FullPermissions = PermBan | PermMute | PermDelete | PermWarn | PermConfig |
	PermManageLocks | PermManageAdmins | PermManageWelcome | PermPin | PermManageRules |
	PermViewAudit | PermEmergencyMode | PermManageGlobalLists | PermRestoreConfig |
	PermManageGroupIntelligence
