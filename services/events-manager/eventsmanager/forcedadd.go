package eventsmanager

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// resolveForcedAddCount treats 0/unset as 1 — same "plain int, sensible
// zero-value fallback" convention as WarnLimit.
func resolveForcedAddCount(configured int) int {
	if configured <= 0 {
		return 1
	}
	return configured
}

// startForcedAdd mutes a newly joined member who hasn't yet added the
// required number of members to the group (DigiAnti's اد اجباری). Unlike
// captcha/forced-join this gate is purely passive: there's no verify
// button, since the only thing that can satisfy it — someone else joining
// via this user's invite — is already tracked by RecordMemberAdd; see
// checkForcedAddSatisfied, called right after that same write.
func (m *Manager) startForcedAdd(ctx context.Context, groupID, userID int64, lang locale.Lang, required int) {
	// AllowInviteWhileMuted (found 2026-08-15): a plain mute revokes
	// can_invite_users along with everything else, which made this gate
	// impossible for the muted member to ever satisfy themselves — they'd
	// need to invite people, but couldn't generate/share an invite link
	// while muted. Every other permission still stays off.
	mute := models.ActionRequest{
		GroupID: groupID, UserID: userID, Action: models.ActionMute,
		Reason:                locale.T(lang, "em.forced_add_notice", required),
		AllowInviteWhileMuted: true,
	}
	m.emit(ctx, mute.ActionSubject(), mute)

	if m.redis != nil {
		if err := m.redis.AddPendingGate(ctx, groupID, userID, "forced_add"); err != nil {
			// Same combined-gate-coordination risk as captcha/forced-join's
			// identical calls (2026-08-10 audit fix).
			m.log.Warn("forcedadd: AddPendingGate failed", logger.Error(err), logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
		}
	}
}

// checkForcedAddSatisfied re-checks one user's total add-count against the
// group's requirement and unmutes them (if every other active gate is also
// satisfied) once it's met. Called from handleJoin right after a
// RecordMemberAdd write — that write is the only event that can ever
// change this count, so there's no need to poll.
func (m *Manager) checkForcedAddSatisfied(ctx context.Context, groupID, adderID int64, required int) {
	if m.redis == nil {
		return
	}
	_, total, err := m.pg.GetMemberAddCounts(ctx, groupID, adderID)
	if err != nil || total < int64(required) {
		return
	}
	anyRemaining, rerr := m.redis.RemovePendingGate(ctx, groupID, adderID, "forced_add")
	if rerr != nil {
		m.log.Warn("forcedadd: RemovePendingGate failed", logger.Error(rerr), logger.Int64("group_id", groupID), logger.Int64("user_id", adderID))
	} else if !anyRemaining {
		unmute := models.ActionRequest{GroupID: groupID, UserID: adderID, Action: models.ActionUnlock, Reason: "forced-add satisfied"}
		m.emit(ctx, unmute.ActionSubject(), unmute)
	}
}
