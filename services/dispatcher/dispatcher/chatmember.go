package dispatcher

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// ── Chat member status changes ─────────────────────────────────────────────────
// Covers: user joins/leaves via invite link, bot added/removed, admin changes.

func (d *Dispatcher) routeChatMember(ctx context.Context, updateID int64, cm *rawChatMember, isMyChatMember bool) error {
	old := cm.OldChatMember.Status
	new := cm.NewChatMember.Status
	user := cm.NewChatMember.User

	action := classifyMemberChange(old, new, user.IsBot, isMyChatMember)
	if action == "" {
		return nil
	}

	d.log.Debug("chat member change",
		logger.String("action", action),
		logger.Int64("user_id", user.ID),
		logger.Int64("chat_id", cm.Chat.ID),
	)

	var join chatActionJoinInfo
	if action == "join" {
		join.Username = user.Username
		join.FirstName = user.FirstName
		if cm.InviteLink != nil {
			join.InviteLink = cm.InviteLink.InviteLink
			join.InviteLinkCreatorID = cm.InviteLink.Creator.ID
		}
	}
	var admin chatActionAdminInfo
	if action == "promoted" {
		admin.IsCreator = new == "creator"
		admin.CanDeleteMessages = cm.NewChatMember.CanDeleteMessages
		admin.CanRestrictMembers = cm.NewChatMember.CanRestrictMembers
		admin.CanPromoteMembers = cm.NewChatMember.CanPromoteMembers
		admin.CanChangeInfo = cm.NewChatMember.CanChangeInfo
		admin.CanPinMessages = cm.NewChatMember.CanPinMessages
		admin.CanManageChat = cm.NewChatMember.CanManageChat
	}
	if err := d.publishChatActionVia(ctx, updateID, cm.Chat.ID, user.ID, action, join, admin, cm.Date); err != nil {
		return err
	}

	// Profile scan on every join
	if action == "join" {
		if err := d.publishProfileScan(ctx, user); err != nil {
			return err
		}
	}
	return nil
}

// classifyMemberChange maps (old_status, new_status) → action string.
// Telegram member statuses: creator, administrator, member, restricted, left, kicked
func classifyMemberChange(old, new string, isBot, isMyChatMember bool) string {
	switch {
	case (old == "left" || old == "kicked") && (new == "member" || new == "restricted" || new == "administrator"):
		if isBot && isMyChatMember {
			return "bot_added"
		}
		return "join"

	case (old == "member" || old == "administrator" || old == "restricted") && new == "left":
		if isBot && isMyChatMember {
			return "bot_removed"
		}
		return "leave"

	case new == "kicked":
		return "kicked"

	case old == "member" && new == "administrator":
		if isBot && isMyChatMember {
			return "bot_promoted"
		}
		return "promoted"

	case old == "administrator" && new == "member":
		if isBot && isMyChatMember {
			return "bot_demoted"
		}
		return "demoted"

	// Plan 074: any transition INTO "creator" (ownership transfer, or the
	// bot first learning of an existing owner), and a former creator
	// demoted to plain administrator during an ownership transfer (still
	// an admin, just re-evaluated at their new administrator-tier
	// rights), were previously matched by no case at all — silently
	// dropped, so group creators were never even recorded as admins. Both
	// reuse the "promoted" action string rather than "demoted": in both
	// cases the right response is AddAdmin with freshly-derived
	// permissions, never RemoveAdmin — a bot can never itself be
	// "creator" either way, so there's no bot_promoted-style branch to
	// consider. handlePromotion (events-manager) tells creator apart from
	// a regular admin via NewChatMember's own IsCreator flag, not the
	// action string.
	case (new == "creator" && old != "creator") || (old == "creator" && new == "administrator"):
		return "promoted"

	case new == "restricted":
		return "restricted"
	}
	return ""
}

// ClassifyMemberChange is the exported version for unit tests.
func ClassifyMemberChange(old, new string, isBot, isMyCM bool) string {
	return classifyMemberChange(old, new, isBot, isMyCM)
}
