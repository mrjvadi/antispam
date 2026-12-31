package cmdhandler

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// adminreload.go implements /reloadadmins (plan 081) — a manual,
// explicitly-triggered admin-permission resync against Telegram's live
// getChatAdministrators. The only other path that keeps group_admins in
// sync (action-worker's admin_reconcile_sweep) is disabled by default and
// deliberately never re-syncs an already-tracked admin's permissions, to
// avoid silently overwriting a manual override (see plan 077/074's own
// scope notes). This command is different: a real admin explicitly asked
// for a resync right now, so upserting every current admin's real
// permissions — not just adding missing ones — is exactly what was
// requested, not an unwanted background side effect. Also closes plan
// 074's own flagged "no automatic backfill" gap for any admin promoted
// before that fix landed: running this command re-derives their real
// permissions immediately, no re-promotion needed.

// permissionsForChatAdmin mirrors events-manager's permissionsForPromotion
// and action-worker's permissionsForReconciledAdmin — the third, necessarily
// separate copy of the exact same creator/regular-admin branch (three
// independent Go modules, no shared type to hang one implementation off
// of). Kept in sync by hand, same as chatAdmin's own rights fields.
func permissionsForChatAdmin(a chatAdmin) int {
	if a.Status == "creator" {
		return groupsettings.FullPermissions
	}
	return groupsettings.PermissionsFromTelegramRights(groupsettings.TelegramAdminRights{
		CanDeleteMessages:  a.CanDeleteMessages,
		CanRestrictMembers: a.CanRestrictMembers,
		CanPromoteMembers:  a.CanPromoteMembers,
		CanChangeInfo:      a.CanChangeInfo,
		CanPinMessages:     a.CanPinMessages,
		CanManageChat:      a.CanManageChat,
	})
}

// syncAdminsFromTelegram fetches a group's live admin list from Telegram
// and reconciles it into group_admins: every current admin is upserted
// with freshly-derived permissions, every admin no longer present is
// removed. Factored out of handleReloadAdminsCommand (2026-08-19) so
// /setup can call the exact same live-Telegram resync as a self-heal
// fallback — see handleSetupCommand's own comment for the real incident
// this closes (a database reset leaves group_admins empty for even the
// group's real owner, and Telegram never resends a status-change event
// just because our own state was wiped).
func (h *Handler) syncAdminsFromTelegram(ctx context.Context, groupID int64) (updated, removed int, err error) {
	admins, err := h.getChatAdministrators(ctx, groupID)
	if err != nil {
		return 0, 0, err
	}
	snap, err := h.settings.Get(ctx, groupID)
	if err != nil {
		return 0, 0, err
	}

	inTelegram := make(map[int64]bool, len(admins))
	for _, a := range admins {
		if a.IsBot {
			continue // a bot's own admin status is the Bot Registry's concern, never group_admins
		}
		inTelegram[a.UserID] = true
		if _, err := h.settings.AddAdmin(ctx, groupID, groupsettings.Admin{
			UserID:      a.UserID,
			Permissions: permissionsForChatAdmin(a),
			Source:      "reloadadmins",
		}); err != nil {
			h.log.Warn("syncAdminsFromTelegram: AddAdmin failed", logger.Error(err), logger.Int64("group_id", groupID), logger.Int64("user_id", a.UserID))
			continue
		}
		updated++
	}

	for _, existing := range snap.Admins {
		if inTelegram[existing.UserID] {
			continue
		}
		// A manually-granted bot admin (see botadmin.go) is never going to
		// show up in getChatAdministrators by definition — that's the whole
		// point of the feature — so it must survive this reconciliation
		// instead of being wiped the next time /reloadadmins or /setup's
		// self-heal runs. Added 2026-08-18 alongside the /botadmin command.
		if existing.Source == botAdminSource {
			continue
		}
		if _, err := h.settings.RemoveAdmin(ctx, groupID, existing.UserID); err != nil {
			h.log.Warn("syncAdminsFromTelegram: RemoveAdmin failed", logger.Error(err), logger.Int64("group_id", groupID), logger.Int64("user_id", existing.UserID))
			continue
		}
		removed++
	}
	return updated, removed, nil
}

func (h *Handler) handleReloadAdminsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)

	updated, removed, err := h.syncAdminsFromTelegram(ctx, event.ChatID)
	if err != nil {
		h.log.Warn("reloadadmins: sync failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.reloadadmins_failed")}
		h.publishBestEffort(ctx, reply.ActionSubject(), reply)
		h.cleanupCommandMessage(ctx, event)
		return
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID,
		ActorID: event.UserID,
		Action:  "reloadadmins",
		Reason:  "manual admin permission resync",
		Metadata: map[string]any{
			"updated": updated, "removed": removed,
		},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}

	reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.reloadadmins_done", updated, removed)}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)
	h.cleanupCommandMessage(ctx, event)
}
