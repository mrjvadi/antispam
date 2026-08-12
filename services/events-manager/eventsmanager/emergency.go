package eventsmanager

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// applyEmergencyJoinPolicy handles a new join while Emergency/Under-Attack
// mode is active (plan 008 §9.4) — supersedes every other join-gate
// (captcha/forced-join/forced-add): admitting a member conditionally on a
// captcha during an active raid is still admitting them, which is exactly
// what emergency mode exists to prevent. policy is one of "mute" (default),
// "kick", or "reject" — "reject" only has meaning for a chat_join_request
// (see joinrequest.go); a plain join event with policy "reject" is treated
// as "mute" since the user is already a member and there's nothing left to
// reject.
func (m *Manager) applyEmergencyJoinPolicy(ctx context.Context, groupID, userID int64, lang locale.Lang, policy string) {
	if policy == "kick" {
		req := models.ActionRequest{GroupID: groupID, UserID: userID, Action: models.ActionKick, Reason: "emergency mode active"}
		m.emit(ctx, req.ActionSubject(), req)
		return
	}
	req := models.ActionRequest{GroupID: groupID, UserID: userID, Action: models.ActionMute, Reason: locale.T(lang, "em.emergency_muted")}
	m.emit(ctx, req.ActionSubject(), req)
}

// isGloballyVerified backs Settings.SkipVerifiedUsers (plan 008 §9.2) — on
// any error (including no Postgres wired, e.g. tests) it fails closed
// (returns false), which keeps the captcha showing rather than silently
// waving an unverified user through.
func (m *Manager) isGloballyVerified(ctx context.Context, userID int64) bool {
	if m.pg == nil {
		return false
	}
	verified, err := m.pg.IsVerified(ctx, userID)
	if err != nil {
		return false
	}
	return verified
}
