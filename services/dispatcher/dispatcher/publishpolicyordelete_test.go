package dispatcher

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// publishpolicyordelete_test.go covers plan 032: policyOrDeleteActions is
// publishPolicyOrDelete's pure decision logic (see dispatcher.go), tested
// directly here — the actual code path every structural lock now uses,
// not a duplicate of it.

func TestPolicyOrDeleteActions_NoPolicyConfigured_MatchesPublishDeleteShape(t *testing.T) {
	// nil policies map — the exact situation every group that exists
	// today is in, since nothing writes to Settings.Policies yet. This is
	// plan 032's core behavior-preservation guarantee: byte-identical to
	// what publishDelete itself builds.
	got := policyOrDeleteActions(-100123, 555, 42, "media.photo", nil, locale.DefaultLang)
	if len(got) != 1 {
		t.Fatalf("got %d actions, want 1", len(got))
	}
	want := models.ActionRequest{GroupID: -100123, MessageID: 42, Action: models.ActionDelete, Reason: "blocked by group lock"}
	if got[0].GroupID != want.GroupID || got[0].MessageID != want.MessageID || got[0].Action != want.Action || got[0].Reason != want.Reason {
		t.Errorf("got %+v, want %+v (publishDelete-equivalent)", got[0], want)
	}
}

func TestPolicyOrDeleteActions_PolicyDisabled_FallsBackToDelete(t *testing.T) {
	policies := map[models.PolicyKey]models.PolicySpec{
		"media.photo": {Enabled: false, Action: models.PolicyActionBan},
	}
	got := policyOrDeleteActions(-100123, 555, 42, "media.photo", policies, locale.DefaultLang)
	if len(got) != 1 || got[0].Action != models.ActionDelete {
		t.Errorf("got %+v, want a single ActionDelete (policy disabled -> fallback)", got)
	}
}

func TestPolicyOrDeleteActions_UnrelatedPolicyKeyConfigured_FallsBackToDelete(t *testing.T) {
	// A policy exists, but not for the key this lock check is using.
	policies := map[models.PolicyKey]models.PolicySpec{
		"media.video": {Enabled: true, Action: models.PolicyActionBan},
	}
	got := policyOrDeleteActions(-100123, 555, 42, "media.photo", policies, locale.DefaultLang)
	if len(got) != 1 || got[0].Action != models.ActionDelete {
		t.Errorf("got %+v, want a single ActionDelete (no policy for this key)", got)
	}
}

func TestPolicyOrDeleteActions_EnabledPolicy_UsesPolicyAction(t *testing.T) {
	policies := map[models.PolicyKey]models.PolicySpec{
		"media.photo": {Enabled: true, Action: models.PolicyActionMute, Duration: 600, Delete: true},
	}
	got := policyOrDeleteActions(-100123, 555, 42, "media.photo", policies, locale.DefaultLang)
	if len(got) != 3 {
		t.Fatalf("got %d actions, want 3 (delete + mute + the mute's auto-notice)", len(got))
	}
	if got[0].Action != models.ActionDelete {
		t.Errorf("got[0].Action = %q, want delete", got[0].Action)
	}
	if got[1].Action != models.ActionMute || got[1].Duration != 600 {
		t.Errorf("got[1] = %+v, want mute with Duration=600", got[1])
	}
}

func TestPolicyOrDeleteActions_EnabledPolicy_DeleteOnlyAction(t *testing.T) {
	policies := map[models.PolicyKey]models.PolicySpec{
		"media.photo": {Enabled: true, Action: models.PolicyActionDeleteOnly},
	}
	got := policyOrDeleteActions(-100123, 555, 42, "media.photo", policies, locale.DefaultLang)
	if len(got) != 1 || got[0].Action != models.ActionDelete {
		t.Errorf("got %+v, want a single ActionDelete (delete_only policy)", got)
	}
}

// TestPolicyOrDeleteActions_DeleteOnlyWithExplicitDeleteFlag_NoDuplicatePublish
// pins the real live production shape found 2026-08-28: lockmode.go's
// handleLockModeCommand always sets Delete=true alongside Action, for
// every mode including delete_only ("قفل X حذف" style locks store
// exactly {Enabled:true, Action:PolicyActionDeleteOnly, Delete:true}).
// The pre-fix code appended one ActionDelete from the spec.Delete branch
// and a second, identical ActionDelete from the spec.Action branch (since
// DeleteOnly's own ToActionType() is also ActionDelete) — every single
// hit of any lock in plain "delete" mode published two delete requests
// for the same message instead of one.
func TestPolicyOrDeleteActions_DeleteOnlyWithExplicitDeleteFlag_NoDuplicatePublish(t *testing.T) {
	policies := map[models.PolicyKey]models.PolicySpec{
		"forward.any": {Enabled: true, Action: models.PolicyActionDeleteOnly, Delete: true},
	}
	got := policyOrDeleteActions(-100123, 555, 42, "forward.any", policies, locale.DefaultLang)
	if len(got) != 1 {
		t.Fatalf("got %d actions, want exactly 1 (no duplicate delete): %+v", len(got), got)
	}
	if got[0].Action != models.ActionDelete {
		t.Errorf("got[0].Action = %q, want delete", got[0].Action)
	}
}

func TestMediaTypeToPolicyKey(t *testing.T) {
	cases := map[string]models.PolicyKey{
		"document": "media.file", "photo": "media.photo", "video": "media.video",
		"gif": "media.gif", "sticker": "media.sticker", "voice": "media.voice",
		"audio": "media.audio", "video_note": "media.video_note",
	}
	for mediaType, want := range cases {
		if got := mediaTypeToPolicyKey(mediaType); got != want {
			t.Errorf("mediaTypeToPolicyKey(%q) = %q, want %q", mediaType, got, want)
		}
	}
	if got := mediaTypeToPolicyKey("unknown_future_type"); got != "" {
		t.Errorf("mediaTypeToPolicyKey(unknown) = %q, want empty", got)
	}
}
