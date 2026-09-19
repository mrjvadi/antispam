package integration_test

import (
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// vips_test.go covers plan 089 Phase 2's VIP-storage half — a direct
// mirror of exemptions_test.go, since VIPs (اعضای ویژه) use the exact same
// storage shape and semantics as Exemptions, just a deliberately separate
// list (see groupsettings.VIPEntry's own doc comment for why).
func TestVIPStorage(t *testing.T) {
	mongo := mongostoreForIntegration(t)
	settings := groupsettings.New(mongo, nil, time.Minute, logger.Nop())
	ctx := t.Context()

	base := time.Now().UnixNano()
	groupA := -(base % 1_000_000_000) - 3
	groupB := -(base % 1_000_000_000) - 4
	userID := base%1_000_000_000 + 2

	t.Run("never-touched user is not VIP", func(t *testing.T) {
		vip, err := settings.IsVIP(ctx, groupA, userID)
		if err != nil {
			t.Fatalf("IsVIP: %v", err)
		}
		if vip {
			t.Error("a never-touched (group, user) must not be VIP")
		}
	})

	t.Run("AddVIP then IsVIP", func(t *testing.T) {
		if _, err := settings.AddVIP(ctx, groupA, userID, 999, "loyal member"); err != nil {
			t.Fatalf("AddVIP: %v", err)
		}
		vip, err := settings.IsVIP(ctx, groupA, userID)
		if err != nil {
			t.Fatalf("IsVIP: %v", err)
		}
		if !vip {
			t.Fatal("user must be VIP after AddVIP")
		}
	})

	t.Run("group scoping: VIP status in group A must not apply in group B", func(t *testing.T) {
		vip, err := settings.IsVIP(ctx, groupB, userID)
		if err != nil {
			t.Fatalf("IsVIP(groupB): %v", err)
		}
		if vip {
			t.Fatal("VIP status added in group A leaked into group B")
		}
	})

	t.Run("ListVIPs and CountVIPs reflect the add", func(t *testing.T) {
		list, err := settings.ListVIPs(ctx, groupA)
		if err != nil {
			t.Fatalf("ListVIPs: %v", err)
		}
		if len(list) != 1 || list[0].UserID != userID || list[0].Reason != "loyal member" {
			t.Fatalf("got %+v, want one entry for %d with reason %q", list, userID, "loyal member")
		}
		count, err := settings.CountVIPs(ctx, groupA)
		if err != nil {
			t.Fatalf("CountVIPs: %v", err)
		}
		if count != 1 {
			t.Fatalf("CountVIPs = %d, want 1", count)
		}
	})

	t.Run("RemoveVIP then IsVIP", func(t *testing.T) {
		if _, err := settings.RemoveVIP(ctx, groupA, userID); err != nil {
			t.Fatalf("RemoveVIP: %v", err)
		}
		vip, err := settings.IsVIP(ctx, groupA, userID)
		if err != nil {
			t.Fatalf("IsVIP: %v", err)
		}
		if vip {
			t.Fatal("user must not be VIP after RemoveVIP")
		}
		count, err := settings.CountVIPs(ctx, groupA)
		if err != nil {
			t.Fatalf("CountVIPs: %v", err)
		}
		if count != 0 {
			t.Fatalf("CountVIPs = %d, want 0 after removal", count)
		}
	})

	t.Run("RemoveVIP on a user who was never VIP is a no-op, not an error", func(t *testing.T) {
		neverVIP := userID + 1
		if _, err := settings.RemoveVIP(ctx, groupA, neverVIP); err != nil {
			t.Fatalf("RemoveVIP on a never-VIP user returned an error: %v", err)
		}
	})

	t.Run("VIP and Exemption are independent — being one does not imply the other", func(t *testing.T) {
		if _, err := settings.AddExemption(ctx, groupA, userID, 999, "separate list"); err != nil {
			t.Fatalf("AddExemption: %v", err)
		}
		vip, err := settings.IsVIP(ctx, groupA, userID)
		if err != nil {
			t.Fatalf("IsVIP: %v", err)
		}
		if vip {
			t.Fatal("adding an Exemption must not also make the user VIP — they're separate lists")
		}
	})

	t.Run("ClearVIPs revokes every VIP in the group at once", func(t *testing.T) {
		userA, userB := userID+10, userID+11
		if _, err := settings.AddVIP(ctx, groupA, userA, 999, ""); err != nil {
			t.Fatalf("AddVIP userA: %v", err)
		}
		if _, err := settings.AddVIP(ctx, groupA, userB, 999, ""); err != nil {
			t.Fatalf("AddVIP userB: %v", err)
		}
		if _, err := settings.ClearVIPs(ctx, groupA); err != nil {
			t.Fatalf("ClearVIPs: %v", err)
		}
		count, err := settings.CountVIPs(ctx, groupA)
		if err != nil {
			t.Fatalf("CountVIPs: %v", err)
		}
		if count != 0 {
			t.Fatalf("CountVIPs after ClearVIPs = %d, want 0", count)
		}
	})
}

// TestClearFilters covers plan 089 Phase 2 continued's bulk-clear —
// mirrors TestFilterStorage's own setup shape (see that test for the
// single-trigger add/delete/list coverage this doesn't repeat).
func TestClearFilters(t *testing.T) {
	mongo := mongostoreForIntegration(t)
	settings := groupsettings.New(mongo, nil, time.Minute, logger.Nop())
	ctx := t.Context()

	base := time.Now().UnixNano()
	groupID := -(base % 1_000_000_000) - 5

	if _, _, err := settings.SaveFilter(ctx, groupID, "badword1", 999); err != nil {
		t.Fatalf("SaveFilter: %v", err)
	}
	if _, _, err := settings.SaveFilter(ctx, groupID, "badword2", 999); err != nil {
		t.Fatalf("SaveFilter: %v", err)
	}
	if _, err := settings.ClearFilters(ctx, groupID); err != nil {
		t.Fatalf("ClearFilters: %v", err)
	}
	list, err := settings.ListFilters(ctx, groupID)
	if err != nil {
		t.Fatalf("ListFilters: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("ListFilters after ClearFilters = %+v, want empty", list)
	}
}
