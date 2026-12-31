package actionworker_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/services/action-worker/actionworker"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestAggregationKeyFor(t *testing.T) {
	t.Run("message-scoped requests from different producers share a key", func(t *testing.T) {
		a := models.ActionRequest{GroupID: -100, MessageID: 55, Action: models.ActionDelete}
		b := models.ActionRequest{GroupID: -100, MessageID: 55, Action: models.ActionMute}
		if actionworker.AggregationKeyFor(a) != actionworker.AggregationKeyFor(b) {
			t.Error("expected same aggregation key regardless of action type")
		}
	})

	t.Run("global requests key on user only", func(t *testing.T) {
		req := models.ActionRequest{UserID: 42, Action: models.ActionGlobalBan, Global: true}
		if got, want := actionworker.AggregationKeyFor(req), "global:42"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	// Two unrelated ActionSendMessage requests (e.g. command-handler's
	// settings-change confirmation and a log-channel forward) have no
	// MessageID and always UserID=0, so they collide on this key — found
	// live when a log-channel-forward message silently merged with an
	// unrelated settings-confirm sent moments earlier to the same group.
	// This is exactly why such calls must set SkipAggregation: true
	// (checked in Worker.handle before aggregation is ever entered, so not
	// itself unit-testable without a running worker) — this test documents
	// the collision it exists to route around, so the reason doesn't rot.
	t.Run("two unrelated plain sends to the same group collide", func(t *testing.T) {
		a := models.ActionRequest{GroupID: -100, Action: models.ActionSendMessage, Reason: "settings changed"}
		b := models.ActionRequest{GroupID: -100, Action: models.ActionSendMessage, Reason: "log entry"}
		if actionworker.AggregationKeyFor(a) != actionworker.AggregationKeyFor(b) {
			t.Fatal("expected these to collide on the same aggregation key — if this now fails, SkipAggregation may no longer be necessary for plain sends and this comment/guard should be revisited")
		}
	})
}

func TestCoalesceActions_BanSupersedesMuteAndWarn(t *testing.T) {
	reqs := []models.ActionRequest{
		{GroupID: -100, MessageID: 1, Action: models.ActionWarn, Reason: "flood"},
		{GroupID: -100, MessageID: 1, Action: models.ActionBan, Reason: "cross-group spam"},
		{GroupID: -100, MessageID: 1, Action: models.ActionMute, Reason: "nsfw"},
		{GroupID: -100, MessageID: 1, Action: models.ActionDelete, Reason: "nsfw"},
	}

	out := actionworker.CoalesceActions("-100:1", reqs)

	var actions []models.ActionType
	for _, r := range out {
		actions = append(actions, r.Action)
	}
	if !slices.Contains(actions, models.ActionBan) {
		t.Errorf("expected Ban (strongest) to survive coalescing, got %v", actions)
	}
	if slices.Contains(actions, models.ActionMute) || slices.Contains(actions, models.ActionWarn) {
		t.Errorf("expected Mute/Warn to be superseded by Ban, got %v", actions)
	}
	if !slices.Contains(actions, models.ActionDelete) {
		t.Errorf("expected Delete to execute once alongside the punitive winner, got %v", actions)
	}
	if len(out) != 2 {
		t.Errorf("expected exactly 2 coalesced actions (Delete + Ban), got %d: %v", len(out), actions)
	}
	// Court category 5: each winner keeps its own reason; the
	// superseded Warn/Mute reasons ("flood") never merge into them.
	for _, r := range out {
		want := map[models.ActionType]string{models.ActionBan: "cross-group spam", models.ActionDelete: "nsfw"}[r.Action]
		if r.Reason != want {
			t.Errorf("%s winner reason = %q, want its own %q (no merged reasons)", r.Action, r.Reason, want)
		}
	}
}

func TestCoalesceActions_DedupesRepeatedDelete(t *testing.T) {
	reqs := []models.ActionRequest{
		{GroupID: -100, MessageID: 1, Action: models.ActionDelete, Reason: "flood"},
		{GroupID: -100, MessageID: 1, Action: models.ActionDelete, Reason: "link spam"},
	}
	out := actionworker.CoalesceActions("-100:1", reqs)
	if len(out) != 1 {
		t.Fatalf("expected Delete to be deduped to one execution, got %d", len(out))
	}
	// Court category 5: reasons are never concatenated onto the
	// winner — the surviving Delete keeps its own reason and the
	// superseded member is recorded separately by aggregate().
	if out[0].Reason != "flood" {
		t.Errorf("winner must keep its own reason %q, got %q", "flood", out[0].Reason)
	}
	if strings.Contains(out[0].Reason, "link spam") {
		t.Errorf("superseded member's reason must not be merged into the winner, got %q", out[0].Reason)
	}
}

// TestCoalesceActions_UnrelatedSendMessagesKeepWinnerReason is the
// concrete consequence of the key collision documented in
// TestAggregationKeyFor above: without SkipAggregation, two
// independent ActionSendMessage requests still coalesce to one
// execution — which is why SkipAggregation exists — but since the
// fix court (category 5) the winner keeps only its own reason; the
// superseded member is audited separately by aggregate() instead of
// its text being concatenated onto (and lost inside) the winner.
func TestCoalesceActions_UnrelatedSendMessagesKeepWinnerReason(t *testing.T) {
	reqs := []models.ActionRequest{
		{GroupID: -100, Action: models.ActionSendMessage, Reason: "settings changed"},
		{GroupID: -100, Action: models.ActionSendMessage, Reason: "log entry"},
	}
	out := actionworker.CoalesceActions("-100:0", reqs)
	if len(out) != 1 {
		t.Fatalf("expected the two sends to merge into one, got %d: %v", len(out), out)
	}
	if out[0].Reason != "settings changed" {
		t.Errorf("winner must keep its own reason %q, got %q", "settings changed", out[0].Reason)
	}
	if strings.Contains(out[0].Reason, "log entry") {
		t.Errorf("superseded send's text must not be merged into the winner, got %q", out[0].Reason)
	}
}

func TestCoalesceActions_SingleRequestPassesThroughUnchanged(t *testing.T) {
	req := models.ActionRequest{GroupID: -100, MessageID: 1, Action: models.ActionWarn, Reason: "flood"}
	out := actionworker.CoalesceActions("-100:1", []models.ActionRequest{req})
	if len(out) != 1 || out[0].Action != models.ActionWarn {
		t.Errorf("expected single request to pass through unchanged, got %v", out)
	}
}

// TestAggregateStatusIncludes covers the fix for a real, reproducible bug
// found 2026-08-17 via a load test with real concurrent groups/users: a
// follower's RPush can land after the leader has already drained but
// before the leader's lock key expires, making it a follower of a cycle
// that finished without it. The old code trusted a bare "success" status
// unconditionally — even when it was leftover from a completely
// unrelated, already-finished cycle on the same key — and acked without
// the follower's own action ever executing (confirmed end to end: a
// paired Delete+Warn from one duplicate-message violation lost the
// Delete silently; audit_log showed only the Warn). These tests pin the
// fix: a follower must verify its own request's hash is actually listed
// in the status before treating it as success.
func TestAggregateStatusIncludes(t *testing.T) {
	reqA, _ := json.Marshal(models.ActionRequest{GroupID: -100, MessageID: 1, Action: models.ActionDelete})
	reqB, _ := json.Marshal(models.ActionRequest{GroupID: -100, MessageID: 1, Action: models.ActionWarn})
	hashA := actionworker.AggregateMemberHash(reqA)
	hashB := actionworker.AggregateMemberHash(reqB)

	if hashA == hashB {
		t.Fatal("distinct action requests must not hash to the same member id")
	}
	if hashA != actionworker.AggregateMemberHash(reqA) {
		t.Fatal("hashing the same bytes twice must be deterministic")
	}

	t.Run("member present in status is trusted", func(t *testing.T) {
		status := "success:" + hashA + "," + hashB
		if !actionworker.AggregateStatusIncludes(status, hashA) {
			t.Error("expected hashA to be recognized as included")
		}
		if !actionworker.AggregateStatusIncludes(status, hashB) {
			t.Error("expected hashB to be recognized as included")
		}
	})

	t.Run("the exact reproduced bug: a stale success from an unrelated cycle must not be trusted", func(t *testing.T) {
		// Simulates the race: this status was written by a leader that
		// drained and executed ONLY hashB (e.g. Warn, picked up first from
		// a less-congested queue) — hashA (e.g. Delete, still stuck behind
		// a busy critical queue) never made it into that drain at all.
		staleStatus := "success:" + hashB
		if actionworker.AggregateStatusIncludes(staleStatus, hashA) {
			t.Fatal("a request must never be treated as succeeded when its own hash isn't listed in the status — this is exactly the bug that silently dropped a real Delete action under load")
		}
	})

	t.Run("a plain retry status is never mistaken for success", func(t *testing.T) {
		if actionworker.AggregateStatusIncludes("retry", hashA) {
			t.Error("a bare \"retry\" status must never satisfy inclusion")
		}
	})

	t.Run("an empty/missing status is never mistaken for success", func(t *testing.T) {
		if actionworker.AggregateStatusIncludes("", hashA) {
			t.Error("an empty status must never satisfy inclusion")
		}
	})
}
