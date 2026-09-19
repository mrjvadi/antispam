package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// TestReviewQueueLifecycle covers plan 005's step 1 — the SQL behind the
// Review Queue's basic CRUD/lifecycle, previously exercised only by
// in-memory confidence-partitioning unit tests, never against real
// Postgres.
func TestReviewQueueLifecycle(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	if err := pg.Ping(context.Background()); err != nil {
		pg.Close()
		t.Skipf("Postgres not reachable: %v", err)
	}
	defer pg.Close()

	ctx := context.Background()
	groupA := -(time.Now().UnixNano() % 1_000_000_000) - 1
	groupB := -(time.Now().UnixNano() % 1_000_000_000) - 2
	if err := pg.UpsertGroup(ctx, groupA, "", ""); err != nil {
		t.Fatalf("UpsertGroup(groupA): %v", err)
	}
	if err := pg.UpsertGroup(ctx, groupB, "", ""); err != nil {
		t.Fatalf("UpsertGroup(groupB): %v", err)
	}

	newEntry := func(groupID int64) pgstore.ReviewQueueEntry {
		return pgstore.ReviewQueueEntry{
			GroupID: groupID, UserID: 111, MessageID: 222,
			ViolationType: "excess_emoji", RuleName: "emoji_rule", RuleVersion: "v1",
			Detail: "5 emoji", Severity: 1,
		}
	}

	var firstID int64
	t.Run("AddReviewQueueEntry returns a non-zero id", func(t *testing.T) {
		id, err := pg.AddReviewQueueEntry(ctx, newEntry(groupA))
		if err != nil {
			t.Fatalf("AddReviewQueueEntry: %v", err)
		}
		if id == 0 {
			t.Fatal("AddReviewQueueEntry returned id 0")
		}
		firstID = id
	})

	t.Run("CountPendingReviewQueue reflects the add", func(t *testing.T) {
		count, err := pg.CountPendingReviewQueue(ctx, groupA)
		if err != nil {
			t.Fatalf("CountPendingReviewQueue: %v", err)
		}
		if count != 1 {
			t.Fatalf("count = %d, want 1", count)
		}
	})

	var secondID, thirdID int64
	t.Run("ListPendingReviewQueue is oldest-first and honors limit", func(t *testing.T) {
		secondID, err = pg.AddReviewQueueEntry(ctx, newEntry(groupA))
		if err != nil {
			t.Fatalf("AddReviewQueueEntry (2nd): %v", err)
		}
		thirdID, err = pg.AddReviewQueueEntry(ctx, newEntry(groupA))
		if err != nil {
			t.Fatalf("AddReviewQueueEntry (3rd): %v", err)
		}

		list, err := pg.ListPendingReviewQueue(ctx, groupA, 2)
		if err != nil {
			t.Fatalf("ListPendingReviewQueue: %v", err)
		}
		if len(list) != 2 {
			t.Fatalf("got %d entries, want 2 (limit honored)", len(list))
		}
		if list[0].ID != firstID || list[1].ID != secondID {
			t.Fatalf("got ids [%d, %d], want oldest-first [%d, %d]", list[0].ID, list[1].ID, firstID, secondID)
		}
	})

	t.Run("ResolveReviewQueueEntry approves and drops the pending count", func(t *testing.T) {
		resolved, err := pg.ResolveReviewQueueEntry(ctx, firstID, 999, "approved")
		if err != nil {
			t.Fatalf("ResolveReviewQueueEntry: %v", err)
		}
		if resolved.Status != "approved" {
			t.Fatalf("status = %q, want approved", resolved.Status)
		}
		count, err := pg.CountPendingReviewQueue(ctx, groupA)
		if err != nil {
			t.Fatalf("CountPendingReviewQueue: %v", err)
		}
		if count != 2 {
			t.Fatalf("count = %d, want 2 after resolving one of three", count)
		}
	})

	t.Run("resolving the same id twice is a no-op, not a double-action", func(t *testing.T) {
		_, err := pg.ResolveReviewQueueEntry(ctx, firstID, 999, "approved")
		if err == nil {
			t.Fatal("resolving an already-resolved entry succeeded — this would let a queued violation be actioned twice")
		}
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("got error %v, want sql.ErrNoRows", err)
		}
	})

	t.Run("group scoping: entries in group A never appear in group B", func(t *testing.T) {
		list, err := pg.ListPendingReviewQueue(ctx, groupB, 10)
		if err != nil {
			t.Fatalf("ListPendingReviewQueue(groupB): %v", err)
		}
		if len(list) != 0 {
			t.Fatalf("group B's pending list is non-empty: %+v", list)
		}
		count, err := pg.CountPendingReviewQueue(ctx, groupB)
		if err != nil {
			t.Fatalf("CountPendingReviewQueue(groupB): %v", err)
		}
		if count != 0 {
			t.Fatalf("group B's pending count = %d, want 0", count)
		}
	})

	// Clean up the still-pending entries so they don't pollute recommendation
	// stats below if this ever runs against a shared/reused database.
	_, _ = pg.ResolveReviewQueueEntry(ctx, secondID, 999, "dismissed")
	_, _ = pg.ResolveReviewQueueEntry(ctx, thirdID, 999, "dismissed")
}

// TestGetRuleFalsePositiveStats covers plan 005's step 2 — the SQL behind
// the recommendation engine (COUNT(*) FILTER, HAVING, float division),
// never exercised against real Postgres before this. A wrong HAVING
// comparison here means admins get recommended to switch off locks that
// are actually working — bad advice presented with authority, no crash.
func TestGetRuleFalsePositiveStats(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	if err := pg.Ping(context.Background()); err != nil {
		pg.Close()
		t.Skipf("Postgres not reachable: %v", err)
	}
	defer pg.Close()

	ctx := context.Background()
	groupA := -(time.Now().UnixNano() % 1_000_000_000) - 3
	groupB := -(time.Now().UnixNano() % 1_000_000_000) - 4
	if err := pg.UpsertGroup(ctx, groupA, "", ""); err != nil {
		t.Fatalf("UpsertGroup(groupA): %v", err)
	}
	if err := pg.UpsertGroup(ctx, groupB, "", ""); err != nil {
		t.Fatalf("UpsertGroup(groupB): %v", err)
	}

	// addResolved creates n entries for ruleName in groupID, resolving
	// dismissedCount of them as "dismissed" and the rest as "approved" —
	// going through AddReviewQueueEntry + ResolveReviewQueueEntry, the same
	// path production uses, not a direct INSERT.
	addResolved := func(t *testing.T, groupID int64, ruleName string, n, dismissedCount int) {
		t.Helper()
		for i := 0; i < n; i++ {
			id, err := pg.AddReviewQueueEntry(ctx, pgstore.ReviewQueueEntry{
				GroupID: groupID, UserID: 111, MessageID: int64(i), ViolationType: "excess_emoji",
				RuleName: ruleName, RuleVersion: "v1", Detail: "test", Severity: 1,
			})
			if err != nil {
				t.Fatalf("AddReviewQueueEntry: %v", err)
			}
			status := "approved"
			if i < dismissedCount {
				status = "dismissed"
			}
			if _, err := pg.ResolveReviewQueueEntry(ctx, id, 999, status); err != nil {
				t.Fatalf("ResolveReviewQueueEntry: %v", err)
			}
		}
	}

	addPending := func(t *testing.T, groupID int64, ruleName string, n int) {
		t.Helper()
		for i := 0; i < n; i++ {
			if _, err := pg.AddReviewQueueEntry(ctx, pgstore.ReviewQueueEntry{
				GroupID: groupID, UserID: 111, MessageID: int64(1000 + i), ViolationType: "excess_emoji",
				RuleName: ruleName, RuleVersion: "v1", Detail: "test", Severity: 1,
			}); err != nil {
				t.Fatalf("AddReviewQueueEntry (pending): %v", err)
			}
		}
	}

	const minSamples = 5
	const minRate = 0.7

	// Below the sample floor: 3 < 5, all dismissed (rate 1.0) — must not qualify.
	addResolved(t, groupA, "emoji_rule_a", 3, 3)
	// Below the rate floor: 10 samples, 3 dismissed (rate 0.3 < 0.7) — must not qualify.
	addResolved(t, groupA, "emoji_rule_b", 10, 3)
	// Qualifies: 10 samples, 8 dismissed (rate 0.8 >= 0.7, total 10 >= 5).
	addResolved(t, groupA, "emoji_rule_c", 10, 8)
	// A different group's rows for the same rule name must not affect groupA's stats.
	addResolved(t, groupB, "emoji_rule_c", 10, 10)

	t.Run("below sample floor is excluded", func(t *testing.T) {
		stats, err := pg.GetRuleFalsePositiveStats(ctx, groupA, minSamples, minRate)
		if err != nil {
			t.Fatalf("GetRuleFalsePositiveStats: %v", err)
		}
		for _, s := range stats {
			if s.RuleName == "emoji_rule_a" {
				t.Fatalf("emoji_rule_a (3 samples < minSamples=5) should not qualify, got %+v", s)
			}
		}
	})

	t.Run("below rate floor is excluded", func(t *testing.T) {
		stats, err := pg.GetRuleFalsePositiveStats(ctx, groupA, minSamples, minRate)
		if err != nil {
			t.Fatalf("GetRuleFalsePositiveStats: %v", err)
		}
		for _, s := range stats {
			if s.RuleName == "emoji_rule_b" {
				t.Fatalf("emoji_rule_b (rate 0.3 < minRate=0.7) should not qualify, got %+v", s)
			}
		}
	})

	var qualifying *pgstore.RuleStat
	t.Run("qualifies with correct Total/Dismissed/DismissalRate", func(t *testing.T) {
		stats, err := pg.GetRuleFalsePositiveStats(ctx, groupA, minSamples, minRate)
		if err != nil {
			t.Fatalf("GetRuleFalsePositiveStats: %v", err)
		}
		for i := range stats {
			if stats[i].RuleName == "emoji_rule_c" {
				qualifying = &stats[i]
			}
		}
		if qualifying == nil {
			t.Fatalf("emoji_rule_c (rate 0.8, total 10) should qualify, got %+v", stats)
		}
		if qualifying.Total != 10 {
			t.Errorf("Total = %d, want 10", qualifying.Total)
		}
		if qualifying.Dismissed != 8 {
			t.Errorf("Dismissed = %d, want 8", qualifying.Dismissed)
		}
		if diff := qualifying.DismissalRate - 0.8; diff > 0.001 || diff < -0.001 {
			t.Errorf("DismissalRate = %v, want ~0.8 (not integer-division 0)", qualifying.DismissalRate)
		}
	})

	t.Run("pending rows are excluded — the subtlest property of the query", func(t *testing.T) {
		addPending(t, groupA, "emoji_rule_c", 20)

		stats, err := pg.GetRuleFalsePositiveStats(ctx, groupA, minSamples, minRate)
		if err != nil {
			t.Fatalf("GetRuleFalsePositiveStats: %v", err)
		}
		var after *pgstore.RuleStat
		for i := range stats {
			if stats[i].RuleName == "emoji_rule_c" {
				after = &stats[i]
			}
		}
		if after == nil {
			t.Fatal("emoji_rule_c disappeared after adding pending rows")
		}
		if after.Total != 10 || after.Dismissed != 8 {
			t.Fatalf("adding 20 pending rows changed the stats to %+v, want unchanged Total=10 Dismissed=8 — the status IN (...) filter is broken", after)
		}
	})

	t.Run("CountRuleRecommendations matches the qualifying count", func(t *testing.T) {
		count, err := pg.CountRuleRecommendations(ctx, groupA, minSamples, minRate)
		if err != nil {
			t.Fatalf("CountRuleRecommendations: %v", err)
		}
		if count != 1 {
			t.Fatalf("count = %d, want 1 (only emoji_rule_c qualifies)", count)
		}
	})

	t.Run("group scoping: group B's rows do not affect group A's stats", func(t *testing.T) {
		// Already implicitly covered above (groupA's emoji_rule_c stayed at
		// Total=10 despite groupB having 10 more rows for the same rule
		// name), but assert it explicitly too.
		statsB, err := pg.GetRuleFalsePositiveStats(ctx, groupB, minSamples, minRate)
		if err != nil {
			t.Fatalf("GetRuleFalsePositiveStats(groupB): %v", err)
		}
		found := false
		for _, s := range statsB {
			if s.RuleName == "emoji_rule_c" {
				found = true
				if s.Total != 10 || s.Dismissed != 10 {
					t.Fatalf("groupB emoji_rule_c = %+v, want Total=10 Dismissed=10 (its own rows only)", s)
				}
			}
		}
		if !found {
			t.Fatal("groupB's own emoji_rule_c (rate 1.0) should qualify independently of groupA")
		}
	})
}
