package models_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// autonotice_ephemeral_test.go covers the 2026-08-21 request: an automated
// moderation notice ("you were muted for sending a link") must be visible
// only to the offender, via Bot API 10.2's receiver_user_id, instead of
// being announced to the whole group.

func noticeFor(t *testing.T, severity int) (actions []models.ActionRequest, notice *models.ActionRequest) {
	t.Helper()
	ev := models.TextEvent{ChatID: -100123, UserID: 456, MessageID: 789}
	// A notice only exists when the group configured an action beyond a
	// plain delete — since 2026-08-22 that is never the default, so these
	// cases drive it through an explicit mute policy.
	v := models.Violation{Type: "content.link", Rule: "link_spam", Severity: severity,
		PolicyKey: "content.link", Detail: "x"}
	policies := map[models.PolicyKey]models.PolicySpec{
		"content.link": {Enabled: true, Delete: true, Action: models.PolicyActionMute, Duration: 3600},
	}
	actions = models.BuildActionsFromViolations(locale.Fa, ev, []models.Violation{v}, policies)
	for i := range actions {
		if actions[i].Action == models.ActionSendMessage {
			return actions, &actions[i]
		}
	}
	return actions, nil
}

// TestAutoNotice_IsEphemeralToTheOffender is the core of the request.
func TestAutoNotice_IsEphemeralToTheOffender(t *testing.T) {
	// Severity 2 = delete + mute, which is exactly the "you did more than
	// trip a silent delete, so you get told why" case.
	_, notice := noticeFor(t, 2)
	if notice == nil {
		t.Fatal("severity 2 produced no user-facing notice at all")
	}
	if !notice.Ephemeral {
		t.Error("notice is not Ephemeral — the whole group would see the user being moderated")
	}
	if notice.ReceiverUserID != 456 {
		t.Errorf("ReceiverUserID = %d, want the offender 456 — without it Telegram sends "+
			"the message to everyone, which is the behavior this change exists to remove",
			notice.ReceiverUserID)
	}
}

// TestAutoNotice_CarriesUserIdentityForDedup pins the pre-existing bug the
// change also fixes. action-worker's botMessageFingerprint hashes GroupID +
// UserID + text + ReceiverUserID; the notice used to set none of the user
// fields, so two different offenders tripping the same lock inside the
// dedup window hashed identically and the second notice was dropped as a
// duplicate.
func TestAutoNotice_CarriesUserIdentityForDedup(t *testing.T) {
	_, notice := noticeFor(t, 2)
	if notice == nil {
		t.Fatal("no notice produced")
	}
	if notice.UserID != 456 {
		t.Errorf("UserID = %d, want 456 — a notice with no user identity dedups "+
			"against every other user's identical notice", notice.UserID)
	}
}

// TestAutoNotice_DeleteOnlyStillSendsNothing guards the older rule this
// must not disturb (2026-08-18): a plain delete is silent. Making notices
// ephemeral is about who sees them, not about starting to send more.
func TestAutoNotice_DeleteOnlyStillSendsNothing(t *testing.T) {
	ev := models.TextEvent{ChatID: -100123, UserID: 456, MessageID: 789}
	v := models.Violation{Type: "content.link", Rule: "link_spam", Severity: 1, PolicyKey: "content.link", Detail: "x"}
	policies := map[models.PolicyKey]models.PolicySpec{
		"content.link": {Enabled: true, Delete: true, Action: models.PolicyActionDeleteOnly},
	}
	for _, a := range models.BuildActionsFromViolations(locale.Fa, ev, []models.Violation{v}, policies) {
		if a.Action == models.ActionSendMessage {
			t.Fatal("a delete-only policy produced a chat message; it must delete silently")
		}
	}
}

// TestAutoNotice_EveryNoticeIsEphemeral sweeps the severity ladder so a
// future branch can't add a notice that quietly goes group-wide.
func TestAutoNotice_EveryNoticeIsEphemeral(t *testing.T) {
	for _, severity := range []int{1, 2, 3} {
		actions, _ := noticeFor(t, severity)
		for _, a := range actions {
			if a.Action != models.ActionSendMessage {
				continue
			}
			if !a.Ephemeral || a.ReceiverUserID == 0 {
				t.Errorf("severity %d: notice is group-visible (Ephemeral=%v, ReceiverUserID=%d)",
					severity, a.Ephemeral, a.ReceiverUserID)
			}
		}
	}
}
