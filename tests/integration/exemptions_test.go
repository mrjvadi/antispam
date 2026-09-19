package integration_test

import (
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// exemptions_test.go covers plan 004's exemption-storage half.
//
// Drift note (2026-08-04): the plan was written against a since-removed
// shared/mongostore/exemptions.go (IsExempt/AddExemption/RemoveExemption/
// ListExemptions/CountExemptions as *mongostore.Store methods). That file
// no longer exists — exemptions were folded into the group's own settings
// document (see shared/groupsettings/exemptions.go's own doc comment:
// "folded into the group's own settings document ... so this is a plain
// UpdateSettings call"). The same-named methods now live on
// *groupsettings.Store instead, with identical semantics — this test
// targets the real current location, achieving the plan's actual intent
// (exemption storage correctness, and critically, that an exemption in one
// group never leaks into another) rather than the stale one.
//
// message-analyzer's own per-message isExempt is a separate, pure function
// over an already-fetched groupsettings.Settings value (no I/O) — covered
// by services/message-analyzer/msganalyzer/filters_test.go instead, not
// here.
func TestExemptionStorage(t *testing.T) {
	mongo := mongostoreForIntegration(t)
	settings := groupsettings.New(mongo, nil, time.Minute, logger.Nop())
	ctx := t.Context()

	base := time.Now().UnixNano()
	groupA := -(base % 1_000_000_000) - 1
	groupB := -(base % 1_000_000_000) - 2
	userID := base%1_000_000_000 + 1

	t.Run("never-touched user is not exempt", func(t *testing.T) {
		exempt, err := settings.IsExempt(ctx, groupA, userID)
		if err != nil {
			t.Fatalf("IsExempt: %v", err)
		}
		if exempt {
			t.Error("a never-touched (group, user) must not be exempt")
		}
	})

	t.Run("AddExemption then IsExempt", func(t *testing.T) {
		if _, err := settings.AddExemption(ctx, groupA, userID, 999, "trusted"); err != nil {
			t.Fatalf("AddExemption: %v", err)
		}
		exempt, err := settings.IsExempt(ctx, groupA, userID)
		if err != nil {
			t.Fatalf("IsExempt: %v", err)
		}
		if !exempt {
			t.Fatal("user must be exempt after AddExemption")
		}
	})

	t.Run("group scoping: exemption in group A must not apply in group B", func(t *testing.T) {
		// This is the highest-value case in the whole plan: an exemption
		// leaking across groups would silently disable moderation in an
		// unrelated group with no error and no visible symptom.
		exempt, err := settings.IsExempt(ctx, groupB, userID)
		if err != nil {
			t.Fatalf("IsExempt(groupB): %v", err)
		}
		if exempt {
			t.Fatal("an exemption added in group A leaked into group B — this would silently disable moderation in an unrelated group")
		}
	})

	t.Run("ListExemptions and CountExemptions reflect the add", func(t *testing.T) {
		list, err := settings.ListExemptions(ctx, groupA)
		if err != nil {
			t.Fatalf("ListExemptions: %v", err)
		}
		if len(list) != 1 || list[0].UserID != userID || list[0].Reason != "trusted" {
			t.Fatalf("got %+v, want one entry for %d with reason %q", list, userID, "trusted")
		}
		count, err := settings.CountExemptions(ctx, groupA)
		if err != nil {
			t.Fatalf("CountExemptions: %v", err)
		}
		if count != 1 {
			t.Fatalf("CountExemptions = %d, want 1", count)
		}
	})

	t.Run("RemoveExemption then IsExempt", func(t *testing.T) {
		if _, err := settings.RemoveExemption(ctx, groupA, userID); err != nil {
			t.Fatalf("RemoveExemption: %v", err)
		}
		exempt, err := settings.IsExempt(ctx, groupA, userID)
		if err != nil {
			t.Fatalf("IsExempt: %v", err)
		}
		if exempt {
			t.Fatal("user must not be exempt after RemoveExemption")
		}
		count, err := settings.CountExemptions(ctx, groupA)
		if err != nil {
			t.Fatalf("CountExemptions: %v", err)
		}
		if count != 0 {
			t.Fatalf("CountExemptions = %d, want 0 after removal", count)
		}
	})

	t.Run("RemoveExemption on a user who was never exempt is a no-op, not an error", func(t *testing.T) {
		neverExempt := userID + 1
		if _, err := settings.RemoveExemption(ctx, groupA, neverExempt); err != nil {
			t.Fatalf("RemoveExemption on a never-exempt user returned an error: %v", err)
		}
	})
}
