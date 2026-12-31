package groupsettings

import (
	"context"
	"testing"
	"time"
)

// immunity_test.go covers fix-COURT.md package 1: the shared three-state
// immunity decision. All ids are synthetic.

func immunitySnapshot() *Snapshot {
	expired := time.Now().Add(-time.Hour)
	return &Snapshot{
		GroupID: -1001,
		Settings: Settings{
			VIPs:       map[string]VIPEntry{"11": {AddedBy: 99}},
			Exemptions: map[string]ExemptionEntry{"12": {AddedBy: 99}},
		},
		Admins: []Admin{
			{UserID: 13, Permissions: PermBan, Source: "telegram_promotion"},
			{UserID: 14, Permissions: FullPermissions, Source: "creator"},
			{UserID: 15, Permissions: PermBan, Source: "telegram_promotion", ExpiresAt: &expired},
			{UserID: 16, Permissions: FullPermissions, Source: "manual"},
			{UserID: 17, Permissions: FullPermissions, Source: "telegram_promotion"},
		},
		UpdatedAt: time.Now(),
	}
}

func TestImmunityInSnapshot(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name    string
		userID  int64
		state   ImmunityState
		reason  string
		creator bool
	}{
		{"vip", 11, ImmunityImmune, ImmunityReasonVIP, false},
		{"exempt", 12, ImmunityImmune, ImmunityReasonExempt, false},
		{"real admin same group", 13, ImmunityImmune, ImmunityReasonAdmin, false},
		{"creator", 14, ImmunityImmune, ImmunityReasonCreator, true},
		{"expired admin is not immune", 15, ImmunityNotImmune, ImmunityReasonNotImmune, false},
		{"manual bot admin is admin not creator", 16, ImmunityImmune, ImmunityReasonAdmin, false},
		{"telegram-synced full permissions is creator", 17, ImmunityImmune, ImmunityReasonCreator, true},
		{"ordinary member", 42, ImmunityNotImmune, ImmunityReasonNotImmune, false},
		{"anonymous admin pseudo id", telegramAnonymousAdminUserID, ImmunityImmune, ImmunityReasonAnonymousAdmin, false},
		{"zero target unknown", 0, ImmunityUnknown, ImmunityReasonUnknown, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ImmunityInSnapshot(immunitySnapshot(), -1001, tc.userID, now)
			if got.State != tc.state || got.Reason != tc.reason || got.Creator != tc.creator {
				t.Errorf("got %+v, want state=%v reason=%q creator=%v", got, tc.state, tc.reason, tc.creator)
			}
		})
	}
}

func TestImmunityInSnapshot_UnknownShapesFailClosed(t *testing.T) {
	now := time.Now()
	degraded := immunitySnapshot()
	degraded.Degraded = true
	otherGroup := immunitySnapshot()
	otherGroup.GroupID = -2002
	for name, snap := range map[string]*Snapshot{
		"nil snapshot":     nil,
		"degraded default": degraded,
		"other group":      otherGroup,
		"default no lists": {GroupID: -1001, Settings: defaultSettings(), Degraded: true},
	} {
		t.Run(name, func(t *testing.T) {
			// Even a VIP id must read unknown, never not-immune, when the
			// snapshot cannot be trusted.
			if got := ImmunityInSnapshot(snap, -1001, 11, now); got.State != ImmunityUnknown {
				t.Errorf("got %+v, want unknown", got)
			}
		})
	}
}

// ProducerImmunityInSnapshot is the shared producer gate: degraded or
// mismatched snapshots are unknown (never not-immune), while a snapshot
// whose group identity was not stamped still decides immune/not-immune.
func TestProducerImmunityInSnapshot(t *testing.T) {
	now := time.Now()
	degraded := immunitySnapshot()
	degraded.Degraded = true
	unstamped := immunitySnapshot()
	unstamped.GroupID = 0
	cases := []struct {
		name    string
		snap    *Snapshot
		groupID int64
		userID  int64
		want    ImmunityState
	}{
		{"vip immune", immunitySnapshot(), -1001, 11, ImmunityImmune},
		{"ordinary not immune", immunitySnapshot(), -1001, 42, ImmunityNotImmune},
		{"degraded unknown even for ordinary", degraded, -1001, 42, ImmunityUnknown},
		{"degraded unknown even for vip", degraded, -1001, 11, ImmunityUnknown},
		{"nil unknown", nil, -1001, 42, ImmunityUnknown},
		{"mismatched group unknown", immunitySnapshot(), -2002, 42, ImmunityUnknown},
		{"unstamped snapshot decides", unstamped, -1001, 11, ImmunityImmune},
		{"group from snapshot", immunitySnapshot(), 0, 42, ImmunityNotImmune},
		{"zero target unknown", immunitySnapshot(), -1001, 0, ImmunityUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ProducerImmunityInSnapshot(tc.snap, tc.groupID, tc.userID, now); got.State != tc.want {
				t.Errorf("got %+v, want state %v", got, tc.want)
			}
		})
	}
}

func TestCheckImmunity_NoStoreIsUnknown(t *testing.T) {
	var s *Store
	res, err := s.CheckImmunity(context.Background(), -1001, 42)
	if err == nil || res.State != ImmunityUnknown {
		t.Errorf("got %+v err=%v, want unknown with error", res, err)
	}
	s = &Store{}
	res, err = s.CheckImmunity(context.Background(), -1001, 42)
	if err == nil || res.State != ImmunityUnknown {
		t.Errorf("got %+v err=%v, want unknown with error", res, err)
	}
}
