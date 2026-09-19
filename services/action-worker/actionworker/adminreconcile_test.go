package actionworker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// adminreconcile_test.go covers plan 037's admin reconciliation sweep.

func sortedInt64(s []int64) []int64 {
	out := slices.Clone(s)
	slices.Sort(out)
	return out
}

func TestDiffAdmins_NoChange(t *testing.T) {
	toAdd, toRemove := diffAdmins([]int64{1, 2}, []groupsettings.Admin{{UserID: 1}, {UserID: 2}})
	if len(toAdd) != 0 || len(toRemove) != 0 {
		t.Errorf("toAdd=%v toRemove=%v, want both empty", toAdd, toRemove)
	}
}

func TestDiffAdmins_AddOnly(t *testing.T) {
	toAdd, toRemove := diffAdmins([]int64{1, 2, 3}, []groupsettings.Admin{{UserID: 1}})
	if got := sortedInt64(toAdd); len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Errorf("toAdd = %v, want [2 3]", toAdd)
	}
	if len(toRemove) != 0 {
		t.Errorf("toRemove = %v, want empty", toRemove)
	}
}

func TestDiffAdmins_RemoveOnly(t *testing.T) {
	toAdd, toRemove := diffAdmins([]int64{1}, []groupsettings.Admin{{UserID: 1}, {UserID: 2}, {UserID: 3}})
	if len(toAdd) != 0 {
		t.Errorf("toAdd = %v, want empty", toAdd)
	}
	if got := sortedInt64(toRemove); len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Errorf("toRemove = %v, want [2 3]", toRemove)
	}
}

func TestDiffAdmins_AddAndRemove(t *testing.T) {
	toAdd, toRemove := diffAdmins([]int64{1, 4}, []groupsettings.Admin{{UserID: 1}, {UserID: 2}})
	if len(toAdd) != 1 || toAdd[0] != 4 {
		t.Errorf("toAdd = %v, want [4]", toAdd)
	}
	if len(toRemove) != 1 || toRemove[0] != 2 {
		t.Errorf("toRemove = %v, want [2]", toRemove)
	}
}

func TestDiffAdmins_EmptyBothSides(t *testing.T) {
	toAdd, toRemove := diffAdmins(nil, nil)
	if len(toAdd) != 0 || len(toRemove) != 0 {
		t.Errorf("toAdd=%v toRemove=%v, want both empty", toAdd, toRemove)
	}
}

func TestGetChatAdministrators_ExcludesNothingAtClientLevel(t *testing.T) {
	// getChatAdministrators itself returns every admin including bots —
	// bot-filtering is handleAdminReconcileTask's job (IsBot is carried
	// through so the caller can filter), not this client method's.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":[
			{"status":"creator","user":{"id":100,"is_bot":false}},
			{"status":"administrator","user":{"id":200,"is_bot":true}}
		]}`))
	}))
	defer srv.Close()

	c := &telegramClient{token: "test-token", apiBase: srv.URL, httpClient: srv.Client(), log: logger.Nop()}
	admins, err := c.getChatAdministrators(context.Background(), -100123)
	if err != nil {
		t.Fatalf("getChatAdministrators: %v", err)
	}
	if len(admins) != 2 {
		t.Fatalf("got %d admins, want 2", len(admins))
	}
	if admins[0].UserID != 100 || admins[0].IsBot {
		t.Errorf("admins[0] = %+v, want {100 false}", admins[0])
	}
	if admins[1].UserID != 200 || !admins[1].IsBot {
		t.Errorf("admins[1] = %+v, want {200 true}", admins[1])
	}
}

func TestGetChatAdministrators_UnmarshalErrorSurfaces(t *testing.T) {
	// Unlike most *Result methods in this file, getChatAdministrators
	// returns a real error on an unexpected shape rather than silently
	// ignoring it — this data drives real AddAdmin/RemoveAdmin mutations,
	// so failing loudly here matters more than elsewhere.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		raw, _ := json.Marshal(map[string]any{"ok": true, "result": true})
		_, _ = w.Write(raw)
	}))
	defer srv.Close()

	c := &telegramClient{token: "test-token", apiBase: srv.URL, httpClient: srv.Client(), log: logger.Nop()}
	if _, err := c.getChatAdministrators(context.Background(), -100123); err == nil {
		t.Error("expected an unmarshal error for a non-array result, got nil")
	}
}

// TestGetChatAdministrators_ParsesStatusAndRights is plan 074's own
// regression test: Status and the 6 real Telegram rights fields were
// previously discarded entirely by this client method (only user.id/
// is_bot survived), which is exactly why the reconcile sweep had no way
// to derive anything but a hardcoded default permission set.
func TestGetChatAdministrators_ParsesStatusAndRights(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":[
			{"status":"creator","user":{"id":100,"is_bot":false}},
			{"status":"administrator","user":{"id":200,"is_bot":false},
			 "can_delete_messages":true,"can_restrict_members":true,"can_promote_members":false,
			 "can_change_info":true,"can_pin_messages":false,"can_manage_chat":true}
		]}`))
	}))
	defer srv.Close()

	c := &telegramClient{token: "test-token", apiBase: srv.URL, httpClient: srv.Client(), log: logger.Nop()}
	admins, err := c.getChatAdministrators(context.Background(), -100123)
	if err != nil {
		t.Fatalf("getChatAdministrators: %v", err)
	}
	if admins[0].Status != "creator" {
		t.Errorf("admins[0].Status = %q, want creator", admins[0].Status)
	}
	want := telegramChatAdmin{
		UserID: 200, IsBot: false, Status: "administrator",
		CanDeleteMessages: true, CanRestrictMembers: true, CanPromoteMembers: false,
		CanChangeInfo: true, CanPinMessages: false, CanManageChat: true,
	}
	if admins[1] != want {
		t.Errorf("admins[1] = %+v, want %+v", admins[1], want)
	}
}

func TestPermissionsForReconciledAdmin_Creator(t *testing.T) {
	got := permissionsForReconciledAdmin(telegramChatAdmin{Status: "creator"})
	if got != groupsettings.FullPermissions {
		t.Fatalf("creator permissions = %d, want FullPermissions (%d)", got, groupsettings.FullPermissions)
	}
}

func TestPermissionsForReconciledAdmin_RegularAdminUsesRealRights(t *testing.T) {
	got := permissionsForReconciledAdmin(telegramChatAdmin{
		Status: "administrator", CanChangeInfo: true, CanPinMessages: true,
	})
	if got&groupsettings.PermManageLocks == 0 {
		t.Fatal("an admin reconciled with can_change_info must be able to open /panel (PermManageLocks)")
	}
	if got&groupsettings.PermPin == 0 {
		t.Fatal("can_pin_messages must map to PermPin")
	}
}

func TestPermissionsForReconciledAdmin_MissingLookupIsZero(t *testing.T) {
	// The zero-value telegramChatAdmin{} is exactly what byUserID[userID]
	// returns for a defensive lookup miss in handleAdminReconcileTask —
	// must degrade to no permissions, never a guess.
	if got := permissionsForReconciledAdmin(telegramChatAdmin{}); got != 0 {
		t.Fatalf("zero-value admin = %d, want 0", got)
	}
}

// diffBotPermissions covers the bot_group_permissions half of the sweep
// (this task's whole point): unlike diffAdmins' plain add/remove ID lists,
// each result here carries the real per-capability rights Telegram
// reported, not a hardcoded true/false block.

func TestDiffBotPermissions_PartialRightsNotApproximated(t *testing.T) {
	// The exact live bug this closes: a bot with can_delete_messages=true,
	// can_restrict_members=false must be written as exactly that — not
	// rounded up to all-true or down to all-false.
	got := diffBotPermissions(
		[]telegramChatAdmin{{UserID: 8835321982, IsBot: true, CanDeleteMessages: true, CanRestrictMembers: false}},
		[]pgstore.BotGroupPermission{{BotID: 8835321982, CanBan: false, CanMute: false, CanDelete: false, CanRestrict: false}},
	)
	if len(got) != 1 {
		t.Fatalf("got %d diffs, want 1: %+v", len(got), got)
	}
	want := botPermissionDiff{BotID: 8835321982, CanBan: false, CanMute: false, CanDelete: true, CanRestrict: false}
	if got[0] != want {
		t.Errorf("diff = %+v, want %+v", got[0], want)
	}
}

func TestDiffBotPermissions_NewBotGetsRealRights(t *testing.T) {
	// No prior recorded row at all (e.g. this reconcile pass is the first
	// thing to ever see this bot) still counts as drift — same as
	// diffAdmins treating an unseen ID as toAdd.
	got := diffBotPermissions(
		[]telegramChatAdmin{{UserID: 42, IsBot: true, CanDeleteMessages: true, CanRestrictMembers: true}},
		nil,
	)
	if len(got) != 1 {
		t.Fatalf("got %d diffs, want 1: %+v", len(got), got)
	}
	want := botPermissionDiff{BotID: 42, CanBan: true, CanMute: true, CanDelete: true, CanRestrict: true}
	if got[0] != want {
		t.Errorf("diff = %+v, want %+v", got[0], want)
	}
}

func TestDiffBotPermissions_DroppedAdminGetsZeroed(t *testing.T) {
	// A bot previously recorded with real permissions but no longer even
	// in the admin list (demoted to plain member, or removed outright)
	// must be zeroed out — it can't act with elevated rights any more.
	got := diffBotPermissions(
		nil,
		[]pgstore.BotGroupPermission{{BotID: 99, CanBan: true, CanMute: true, CanDelete: true, CanRestrict: true}},
	)
	if len(got) != 1 {
		t.Fatalf("got %d diffs, want 1: %+v", len(got), got)
	}
	want := botPermissionDiff{BotID: 99}
	if got[0] != want {
		t.Errorf("diff = %+v, want %+v (all false)", got[0], want)
	}
}

func TestDiffBotPermissions_AlreadyZeroedDroppedBotIsNoOp(t *testing.T) {
	// A previously-demoted bot already recorded as all-false must not
	// trigger a redundant write/log every single tick forever.
	got := diffBotPermissions(
		nil,
		[]pgstore.BotGroupPermission{{BotID: 99}},
	)
	if len(got) != 0 {
		t.Errorf("got %d diffs, want 0 (already zeroed): %+v", len(got), got)
	}
}

func TestDiffBotPermissions_MatchingRecordIsNoOp(t *testing.T) {
	// A bot whose recorded row already matches its real current Telegram
	// rights must not be re-written or re-logged every tick — quiet unless
	// something actually moved, same discipline as diffAdmins/
	// handleAdminReconcileTask's own toAdd/toRemove logging gate.
	got := diffBotPermissions(
		[]telegramChatAdmin{{UserID: 7, IsBot: true, CanDeleteMessages: true, CanRestrictMembers: false}},
		[]pgstore.BotGroupPermission{{BotID: 7, CanBan: false, CanMute: false, CanDelete: true, CanRestrict: false}},
	)
	if len(got) != 0 {
		t.Errorf("got %d diffs, want 0 (already matches): %+v", len(got), got)
	}
}

func TestDiffBotPermissions_MixedAddChangeAndRemove(t *testing.T) {
	telegramBotAdmins := []telegramChatAdmin{
		{UserID: 1, IsBot: true, CanDeleteMessages: true, CanRestrictMembers: true},  // unchanged, already recorded correctly
		{UserID: 2, IsBot: true, CanDeleteMessages: false, CanRestrictMembers: true}, // drifted: recorded delete=true, real=false
	}
	recorded := []pgstore.BotGroupPermission{
		{BotID: 1, CanBan: true, CanMute: true, CanDelete: true, CanRestrict: true},
		{BotID: 2, CanBan: true, CanMute: true, CanDelete: true, CanRestrict: true},
		{BotID: 3, CanBan: true, CanMute: true, CanDelete: true, CanRestrict: true}, // no longer an admin at all
	}
	got := diffBotPermissions(telegramBotAdmins, recorded)
	if len(got) != 2 {
		t.Fatalf("got %d diffs, want 2: %+v", len(got), got)
	}
	byBot := make(map[int64]botPermissionDiff, len(got))
	for _, d := range got {
		byBot[d.BotID] = d
	}
	if d, ok := byBot[2]; !ok || d.CanDelete || !d.CanBan || !d.CanMute || !d.CanRestrict {
		t.Errorf("bot 2 diff = %+v, want CanBan/CanMute/CanRestrict=true CanDelete=false", d)
	}
	if d, ok := byBot[3]; !ok || (d != (botPermissionDiff{BotID: 3})) {
		t.Errorf("bot 3 diff = %+v, want all-false zeroing", d)
	}
	if _, ok := byBot[1]; ok {
		t.Errorf("bot 1 should be a no-op (already matches), got a diff")
	}
}
