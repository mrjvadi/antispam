package redisstore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// realGroupIntelTestRedis mirrors keys_test.go's/botregistry_visibility_test.go's
// own realVisibilityTestRedis(t) helper (localhost:6379, skip cleanly if
// unreachable) — duplicated per-file rather than shared, matching this
// package's existing precedent (botregistry_visibility_test.go's own
// comment on the same duplication).
func realGroupIntelTestRedis(t *testing.T) *Store {
	t.Helper()
	addr := "localhost:6379"
	client := redis.NewClient(&redis.Options{Addr: addr, DialTimeout: time.Second})
	if err := client.Ping(context.Background()).Err(); err != nil {
		client.Close()
		t.Skipf("Redis not available: %v", err)
	}
	client.Close()
	return New(addr, "", 0, 0, 0)
}

// uniqueGIInput returns a fresh, valid GIObserveEventInput scoped to IDs
// unique to this test run, so repeated executions never collide on a
// leftover key from a previous run.
func uniqueGIInput(t *testing.T) GIObserveEventInput {
	t.Helper()
	base := time.Now().UnixNano()
	return GIObserveEventInput{
		GroupID:      base,
		EventID:      fmt.Sprintf("evt-%d", base),
		UserID:       base + 1,
		HMACKey:      []byte("test-hmac-key-do-not-use-in-prod"),
		WindowBucket: fmt.Sprintf("w-%d", base),
		DedupTTL:     time.Minute,
		ActiveTTL:    10 * time.Minute,
		BucketTTL:    time.Hour,
		UsercapTTL:   time.Hour,
		PerUserCap:   3,
	}
}

func TestGIObserveEvent_FirstDeliveryIsAccepted(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	in := uniqueGIInput(t)

	res, err := s.GIObserveEvent(ctx, in)
	if err != nil {
		t.Fatalf("GIObserveEvent: %v", err)
	}
	if res.Status != GIObserveAccepted {
		t.Errorf("Status = %q, want %q", res.Status, GIObserveAccepted)
	}
	if res.MessageCount != 1 {
		t.Errorf("MessageCount = %d, want 1", res.MessageCount)
	}
	if res.ContributorCount != 1 {
		t.Errorf("ContributorCount = %d, want 1", res.ContributorCount)
	}
}

func TestGIObserveEvent_ReplayOfSameEventIDIsDuplicate(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	in := uniqueGIInput(t)

	first, err := s.GIObserveEvent(ctx, in)
	if err != nil {
		t.Fatalf("first GIObserveEvent: %v", err)
	}
	if first.Status != GIObserveAccepted {
		t.Fatalf("first Status = %q, want %q", first.Status, GIObserveAccepted)
	}

	second, err := s.GIObserveEvent(ctx, in)
	if err != nil {
		t.Fatalf("second (replay) GIObserveEvent: %v", err)
	}
	if second.Status != GIObserveDuplicate {
		t.Errorf("second Status = %q, want %q", second.Status, GIObserveDuplicate)
	}
	// A duplicate must not double-count: the aggregate state should read
	// back exactly what the first, accepted delivery left it at.
	if second.MessageCount != 1 {
		t.Errorf("second MessageCount = %d, want unchanged 1 (a replay must not double-count)", second.MessageCount)
	}
	if second.ContributorCount != 1 {
		t.Errorf("second ContributorCount = %d, want unchanged 1", second.ContributorCount)
	}
}

func TestGIObserveEvent_DifferentUsersAccumulateContributors(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	base := uniqueGIInput(t)

	in1 := base
	in1.EventID = base.EventID + "-a"
	in1.UserID = base.UserID
	res1, err := s.GIObserveEvent(ctx, in1)
	if err != nil {
		t.Fatalf("event 1: %v", err)
	}

	in2 := base
	in2.EventID = base.EventID + "-b"
	in2.UserID = base.UserID + 100
	res2, err := s.GIObserveEvent(ctx, in2)
	if err != nil {
		t.Fatalf("event 2: %v", err)
	}

	if res1.Status != GIObserveAccepted || res2.Status != GIObserveAccepted {
		t.Fatalf("expected both accepted, got %q and %q", res1.Status, res2.Status)
	}
	if res2.MessageCount != 2 {
		t.Errorf("MessageCount after 2 distinct events = %d, want 2", res2.MessageCount)
	}
	if res2.ContributorCount != 2 {
		t.Errorf("ContributorCount after 2 distinct users = %d, want 2", res2.ContributorCount)
	}
}

func TestGIObserveEvent_PerUserCapStopsCountingButKeepsActiveFresh(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	base := uniqueGIInput(t)
	base.PerUserCap = 2

	var last GIObserveResult
	// perUserCap=2, so events 1-2 from this same user are accepted, and
	// event 3 onward from the same user is capped.
	for i := 1; i <= 3; i++ {
		in := base
		in.EventID = fmt.Sprintf("%s-%d", base.EventID, i)
		res, err := s.GIObserveEvent(ctx, in)
		if err != nil {
			t.Fatalf("event %d: %v", i, err)
		}
		last = res
		if i <= 2 && res.Status != GIObserveAccepted {
			t.Errorf("event %d Status = %q, want %q", i, res.Status, GIObserveAccepted)
		}
		if i == 3 && res.Status != GIObserveCapped {
			t.Errorf("event %d Status = %q, want %q", i, res.Status, GIObserveCapped)
		}
	}

	// The capped 3rd event must not have incremented the aggregate beyond
	// what the first 2 accepted events already produced.
	if last.MessageCount != 2 {
		t.Errorf("MessageCount after cap = %d, want unchanged at 2", last.MessageCount)
	}

	// Active membership must still have been refreshed on the capped
	// event — the group itself is genuinely active even though this one
	// user's contribution stopped counting toward the aggregate.
	ttl := s.rdb.TTL(ctx, giActiveKey(base.GroupID)).Val()
	if ttl <= 0 {
		t.Errorf("gi:active TTL = %v after a capped event, want it refreshed (> 0)", ttl)
	}
}

func TestGIObserveEvent_AllTouchedKeysCarryATTL(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	in := uniqueGIInput(t)

	res, err := s.GIObserveEvent(ctx, in)
	if err != nil {
		t.Fatalf("GIObserveEvent: %v", err)
	}
	if res.Status != GIObserveAccepted {
		t.Fatalf("Status = %q, want %q", res.Status, GIObserveAccepted)
	}

	uh := uidHash(in.UserID, in.HMACKey)
	keys := map[string]string{
		"dedup":        giDedupKey(in.GroupID, in.EventID),
		"active":       giActiveKey(in.GroupID),
		"bucket":       giBucketKey(in.GroupID, in.WindowBucket),
		"contributors": giContributorsKey(in.GroupID, in.WindowBucket),
		"usercap":      giUsercapKey(in.GroupID, in.WindowBucket, uh),
	}
	for name, key := range keys {
		ttl := s.rdb.TTL(ctx, key).Val()
		if ttl <= 0 {
			t.Errorf("key %s (%s) has no TTL (TTL()=%v) — plan 011 §8.3 requires every key be bounded", name, key, ttl)
		}
	}
}

func TestGIObserveEvent_RejectsInvalidInput(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	valid := uniqueGIInput(t)

	cases := []struct {
		name   string
		mutate func(in GIObserveEventInput) GIObserveEventInput
	}{
		{"zero group id", func(in GIObserveEventInput) GIObserveEventInput { in.GroupID = 0; return in }},
		{"empty event id", func(in GIObserveEventInput) GIObserveEventInput { in.EventID = ""; return in }},
		{"zero user id", func(in GIObserveEventInput) GIObserveEventInput { in.UserID = 0; return in }},
		{"empty hmac key", func(in GIObserveEventInput) GIObserveEventInput { in.HMACKey = nil; return in }},
		{"empty window bucket", func(in GIObserveEventInput) GIObserveEventInput { in.WindowBucket = ""; return in }},
		{"zero dedup ttl", func(in GIObserveEventInput) GIObserveEventInput { in.DedupTTL = 0; return in }},
		{"zero active ttl", func(in GIObserveEventInput) GIObserveEventInput { in.ActiveTTL = 0; return in }},
		{"zero bucket ttl", func(in GIObserveEventInput) GIObserveEventInput { in.BucketTTL = 0; return in }},
		{"zero usercap ttl", func(in GIObserveEventInput) GIObserveEventInput { in.UsercapTTL = 0; return in }},
		{"zero per-user cap", func(in GIObserveEventInput) GIObserveEventInput { in.PerUserCap = 0; return in }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.mutate(valid)
			if _, err := s.GIObserveEvent(ctx, in); err == nil {
				t.Errorf("expected an error for %s, got nil", tc.name)
			}
		})
	}
}

// ── unit tests (no live Redis needed) ───────────────────────────────────────

func TestUidHash_IsDeterministic(t *testing.T) {
	key := []byte("k1")
	a := uidHash(12345, key)
	b := uidHash(12345, key)
	if a != b {
		t.Error("uidHash is not deterministic for the same (userID, key)")
	}
}

func TestUidHash_DiffersByUserID(t *testing.T) {
	key := []byte("k1")
	a := uidHash(111, key)
	b := uidHash(222, key)
	if a == b {
		t.Error("uidHash produced the same digest for two different user IDs")
	}
}

func TestUidHash_DiffersByKey(t *testing.T) {
	a := uidHash(111, []byte("key-a"))
	b := uidHash(111, []byte("key-b"))
	if a == b {
		t.Error("uidHash produced the same digest under two different HMAC keys — rotation would be undetectable")
	}
}

func TestUidHash_DoesNotContainRawUserID(t *testing.T) {
	// Not a rigorous non-reversibility proof (HMAC's preimage resistance
	// already provides that) — just a cheap sanity check that the literal
	// decimal user ID string never appears in the digest's hex output,
	// which is the specific "raw ID embedded visibly in a Redis key"
	// failure mode plan 011 §8.1 calls out.
	id := int64(918273645)
	h := uidHash(id, []byte("some-key"))
	idStr := fmt.Sprintf("%d", id)
	if len(h) < len(idStr) {
		t.Fatalf("digest %q unexpectedly shorter than id string %q", h, idStr)
	}
	for i := 0; i+len(idStr) <= len(h); i++ {
		if h[i:i+len(idStr)] == idStr {
			t.Errorf("digest %q appears to contain the raw decimal user id %q", h, idStr)
		}
	}
}

func TestUidHash_IsFixedLengthHex(t *testing.T) {
	h := uidHash(42, []byte("key"))
	if len(h) != 64 { // hex-encoded SHA-256 = 32 bytes = 64 hex chars
		t.Errorf("len(uidHash) = %d, want 64 (hex-encoded SHA-256)", len(h))
	}
	for _, r := range h {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			t.Errorf("uidHash contains a non-hex character %q in %q", r, h)
			break
		}
	}
}

func TestGIKeyBuilders_ShareGroupIDPrefix(t *testing.T) {
	// Sanity check for the cluster hash-tag note in groupintelligence.go:
	// every key touched by one observeEventScript invocation for a given
	// group should carry that same group_id segment, so that adding
	// braces around it later (for real Cluster deployment) would put them
	// all in one slot without any other change.
	groupID := int64(555)
	window := "w1"
	uh := uidHash(1, []byte("k"))

	keys := []string{
		giDedupKey(groupID, "evt-1"),
		giActiveKey(groupID),
		giBucketKey(groupID, window),
		giContributorsKey(groupID, window),
		giUsercapKey(groupID, window, uh),
	}
	want := fmt.Sprintf(":%d:", groupID)
	wantSuffix := fmt.Sprintf(":%d", groupID)
	for _, k := range keys {
		if !(contains(k, want) || hasSuffix(k, wantSuffix)) {
			t.Errorf("key %q does not carry the group_id segment %d", k, groupID)
		}
	}
}

func contains(s, substr string) bool {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func hasSuffix(s, suffix string) bool {
	return len(s) >= len(suffix) && s[len(s)-len(suffix):] == suffix
}

func TestGIObserveEventInput_Validate(t *testing.T) {
	valid := GIObserveEventInput{
		GroupID:      1,
		EventID:      "e",
		UserID:       2,
		HMACKey:      []byte("k"),
		WindowBucket: "w",
		DedupTTL:     time.Second,
		ActiveTTL:    time.Second,
		BucketTTL:    time.Second,
		UsercapTTL:   time.Second,
		PerUserCap:   1,
	}
	if err := valid.validate(); err != nil {
		t.Errorf("valid input rejected: %v", err)
	}
}

// ═══════════════════════════════════════════════════════════════════════════
// claimAnalysisScript / completeAnalysisScript / FailAnalysisScript
// (plan 011 §8.3, second and third scripts, plus the beyond-spec fail path
// — see groupintelligence.go's package doc comment and plan
// 056-groupintel-claim-complete-analysis-script.md)
// ═══════════════════════════════════════════════════════════════════════════

// uniqueClaimInput returns a fresh, valid ClaimAnalysisInput scoped to IDs
// unique to this test run, mirroring uniqueGIInput's own collision-avoidance
// reasoning.
func uniqueClaimInput(t *testing.T) ClaimAnalysisInput {
	t.Helper()
	base := time.Now().UnixNano()
	return ClaimAnalysisInput{
		AnalysisID:   fmt.Sprintf("an-%d", base),
		GroupID:      base,
		PeriodBucket: fmt.Sprintf("p-%d", base),
		Version:      1,
		BudgetLimit:  10,
		BudgetTTL:    time.Hour,
		PendingTTL:   time.Minute,
	}
}

func TestClaimAnalysis_FirstClaimIsAccepted(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	in := uniqueClaimInput(t)

	res, err := s.ClaimAnalysis(ctx, in)
	if err != nil {
		t.Fatalf("ClaimAnalysis: %v", err)
	}
	if res.Status != ClaimAccepted {
		t.Errorf("Status = %q, want %q", res.Status, ClaimAccepted)
	}
	if res.BudgetCount != 1 {
		t.Errorf("BudgetCount = %d, want 1", res.BudgetCount)
	}
}

func TestClaimAnalysis_SameIDAlreadyPendingIsRejectedWithoutTouchingBudget(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	in := uniqueClaimInput(t)

	first, err := s.ClaimAnalysis(ctx, in)
	if err != nil {
		t.Fatalf("first ClaimAnalysis: %v", err)
	}
	if first.Status != ClaimAccepted {
		t.Fatalf("first Status = %q, want %q", first.Status, ClaimAccepted)
	}

	second, err := s.ClaimAnalysis(ctx, in)
	if err != nil {
		t.Fatalf("second ClaimAnalysis: %v", err)
	}
	if second.Status != ClaimAlreadyPending {
		t.Errorf("second Status = %q, want %q", second.Status, ClaimAlreadyPending)
	}
	if second.BudgetCount != 0 {
		t.Errorf("second BudgetCount = %d, want 0 (already_* never touches budget)", second.BudgetCount)
	}

	// The budget counter must still read exactly what the first, accepted
	// claim left it at — a rejected re-claim of an already-pending id must
	// be a pure no-op on the budget side.
	got := s.rdb.Get(ctx, giBudgetKey(in.GroupID, in.PeriodBucket)).Val()
	if got != "1" {
		t.Errorf("budget counter = %q, want \"1\" (unchanged by the rejected re-claim)", got)
	}
}

func TestClaimAnalysis_BudgetExceededLeavesNoTraceOnTheRejectedID(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	base := uniqueClaimInput(t)
	base.BudgetLimit = 1

	first := base
	first.AnalysisID = base.AnalysisID + "-a"
	res1, err := s.ClaimAnalysis(ctx, first)
	if err != nil {
		t.Fatalf("first ClaimAnalysis: %v", err)
	}
	if res1.Status != ClaimAccepted {
		t.Fatalf("first Status = %q, want %q", res1.Status, ClaimAccepted)
	}

	second := base
	second.AnalysisID = base.AnalysisID + "-b"
	res2, err := s.ClaimAnalysis(ctx, second)
	if err != nil {
		t.Fatalf("second ClaimAnalysis: %v", err)
	}
	if res2.Status != ClaimBudgetExceeded {
		t.Errorf("second Status = %q, want %q", res2.Status, ClaimBudgetExceeded)
	}
	if res2.BudgetCount != 1 {
		t.Errorf("second BudgetCount = %d, want 1 (the pre-existing count, unmodified)", res2.BudgetCount)
	}

	// A budget-rejected claim must leave zero trace on ITS OWN AnalysisID —
	// otherwise a caller retrying with the same id after a budget
	// rejection (reasonable, since nothing was consumed) would find its
	// own prior attempt looking "already_pending".
	exists := s.rdb.Exists(ctx, giAnalysisKey(second.AnalysisID)).Val()
	if exists != 0 {
		t.Errorf("budget-rejected AnalysisID's key exists in Redis, want no trace left behind")
	}
}

func TestCompleteAnalysis_AfterMatchingClaimSucceedsAndCachesResult(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	claim := uniqueClaimInput(t)
	claim.Version = 7

	if res, err := s.ClaimAnalysis(ctx, claim); err != nil || res.Status != ClaimAccepted {
		t.Fatalf("ClaimAnalysis: res=%+v err=%v", res, err)
	}

	complete := CompleteAnalysisInput{
		AnalysisID:    claim.AnalysisID,
		Version:       7,
		ResultRef:     "mongo:profile:abc123",
		ResultVersion: 3,
		CompletedTTL:  time.Hour,
	}
	res, err := s.CompleteAnalysis(ctx, complete)
	if err != nil {
		t.Fatalf("CompleteAnalysis: %v", err)
	}
	if res.Status != CompleteAccepted {
		t.Errorf("Status = %q, want %q", res.Status, CompleteAccepted)
	}

	fields := s.rdb.HGetAll(ctx, giAnalysisKey(claim.AnalysisID)).Val()
	if fields["status"] != "completed" {
		t.Errorf("status field = %q, want \"completed\"", fields["status"])
	}
	if fields["result_ref"] != "mongo:profile:abc123" {
		t.Errorf("result_ref field = %q, want the cached ResultRef", fields["result_ref"])
	}
	if fields["result_version"] != "3" {
		t.Errorf("result_version field = %q, want \"3\"", fields["result_version"])
	}
}

func TestCompleteAnalysis_VersionMismatchRejectedAndLeavesPendingUntouched(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	claim := uniqueClaimInput(t)
	claim.Version = 1

	if res, err := s.ClaimAnalysis(ctx, claim); err != nil || res.Status != ClaimAccepted {
		t.Fatalf("ClaimAnalysis: res=%+v err=%v", res, err)
	}

	complete := CompleteAnalysisInput{
		AnalysisID:    claim.AnalysisID,
		Version:       2, // wrong — the claim used Version 1
		ResultRef:     "mongo:profile:xyz",
		ResultVersion: 1,
		CompletedTTL:  time.Hour,
	}
	res, err := s.CompleteAnalysis(ctx, complete)
	if err != nil {
		t.Fatalf("CompleteAnalysis: %v", err)
	}
	if res.Status != CompleteVersionMismatch {
		t.Errorf("Status = %q, want %q", res.Status, CompleteVersionMismatch)
	}

	status := s.rdb.HGet(ctx, giAnalysisKey(claim.AnalysisID), "status").Val()
	if status != "pending" {
		t.Errorf("status field = %q, want unchanged \"pending\" after a rejected complete", status)
	}
}

func TestCompleteAnalysis_UnknownIDIsNotFound(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()

	res, err := s.CompleteAnalysis(ctx, CompleteAnalysisInput{
		AnalysisID:    fmt.Sprintf("never-claimed-%d", time.Now().UnixNano()),
		Version:       1,
		ResultRef:     "ref",
		ResultVersion: 1,
		CompletedTTL:  time.Hour,
	})
	if err != nil {
		t.Fatalf("CompleteAnalysis: %v", err)
	}
	if res.Status != CompleteNotFound {
		t.Errorf("Status = %q, want %q", res.Status, CompleteNotFound)
	}
}

func TestCompleteAnalysis_DoubleCompleteIsAlreadyCompleted(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	claim := uniqueClaimInput(t)

	if res, err := s.ClaimAnalysis(ctx, claim); err != nil || res.Status != ClaimAccepted {
		t.Fatalf("ClaimAnalysis: res=%+v err=%v", res, err)
	}
	complete := CompleteAnalysisInput{
		AnalysisID: claim.AnalysisID, Version: claim.Version,
		ResultRef: "ref-1", ResultVersion: 1, CompletedTTL: time.Hour,
	}
	if res, err := s.CompleteAnalysis(ctx, complete); err != nil || res.Status != CompleteAccepted {
		t.Fatalf("first CompleteAnalysis: res=%+v err=%v", res, err)
	}

	// A second completion attempt for the same, already-resolved id must
	// not silently overwrite the first result.
	second := complete
	second.ResultRef = "ref-2"
	res, err := s.CompleteAnalysis(ctx, second)
	if err != nil {
		t.Fatalf("second CompleteAnalysis: %v", err)
	}
	if res.Status != CompleteAlreadyCompleted {
		t.Errorf("Status = %q, want %q", res.Status, CompleteAlreadyCompleted)
	}
	if got := s.rdb.HGet(ctx, giAnalysisKey(claim.AnalysisID), "result_ref").Val(); got != "ref-1" {
		t.Errorf("result_ref = %q, want unchanged \"ref-1\" (second complete must not overwrite)", got)
	}
}

func TestFailAnalysis_ReleasesBudgetSlotImmediately(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	claim := uniqueClaimInput(t)
	claim.BudgetLimit = 1

	if res, err := s.ClaimAnalysis(ctx, claim); err != nil || res.Status != ClaimAccepted || res.BudgetCount != 1 {
		t.Fatalf("ClaimAnalysis: res=%+v err=%v", res, err)
	}

	fail := FailAnalysisInput{
		AnalysisID: claim.AnalysisID, GroupID: claim.GroupID, PeriodBucket: claim.PeriodBucket,
		Version: claim.Version, FailedTTL: time.Hour,
	}
	res, err := s.FailAnalysis(ctx, fail)
	if err != nil {
		t.Fatalf("FailAnalysis: %v", err)
	}
	if res.Status != FailAccepted {
		t.Errorf("Status = %q, want %q", res.Status, FailAccepted)
	}
	if res.BudgetCount != 0 {
		t.Errorf("BudgetCount = %d, want 0 (released)", res.BudgetCount)
	}

	status := s.rdb.HGet(ctx, giAnalysisKey(claim.AnalysisID), "status").Val()
	if status != "failed" {
		t.Errorf("status field = %q, want \"failed\"", status)
	}
	got := s.rdb.Get(ctx, giBudgetKey(claim.GroupID, claim.PeriodBucket)).Val()
	if got != "0" {
		t.Errorf("budget counter = %q, want \"0\" after release", got)
	}
}

func TestFailAnalysis_VersionMismatchRejectedAndBudgetStaysConsumed(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	claim := uniqueClaimInput(t)
	claim.Version = 1

	if res, err := s.ClaimAnalysis(ctx, claim); err != nil || res.Status != ClaimAccepted {
		t.Fatalf("ClaimAnalysis: res=%+v err=%v", res, err)
	}

	fail := FailAnalysisInput{
		AnalysisID: claim.AnalysisID, GroupID: claim.GroupID, PeriodBucket: claim.PeriodBucket,
		Version: 999, FailedTTL: time.Hour, // wrong version
	}
	res, err := s.FailAnalysis(ctx, fail)
	if err != nil {
		t.Fatalf("FailAnalysis: %v", err)
	}
	if res.Status != FailVersionMismatch {
		t.Errorf("Status = %q, want %q", res.Status, FailVersionMismatch)
	}

	got := s.rdb.Get(ctx, giBudgetKey(claim.GroupID, claim.PeriodBucket)).Val()
	if got != "1" {
		t.Errorf("budget counter = %q, want unchanged \"1\" after a rejected fail", got)
	}
}

func TestFailAnalysis_ThenNewIDCanClaimTheFreedBudgetSlot(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	base := uniqueClaimInput(t)
	base.BudgetLimit = 1

	first := base
	first.AnalysisID = base.AnalysisID + "-a"
	if res, err := s.ClaimAnalysis(ctx, first); err != nil || res.Status != ClaimAccepted {
		t.Fatalf("first ClaimAnalysis: res=%+v err=%v", res, err)
	}

	second := base
	second.AnalysisID = base.AnalysisID + "-b"
	if res, err := s.ClaimAnalysis(ctx, second); err != nil || res.Status != ClaimBudgetExceeded {
		t.Fatalf("second ClaimAnalysis (expected budget_exceeded): res=%+v err=%v", res, err)
	}

	fail := FailAnalysisInput{
		AnalysisID: first.AnalysisID, GroupID: first.GroupID, PeriodBucket: first.PeriodBucket,
		Version: first.Version, FailedTTL: time.Hour,
	}
	if res, err := s.FailAnalysis(ctx, fail); err != nil || res.Status != FailAccepted {
		t.Fatalf("FailAnalysis: res=%+v err=%v", res, err)
	}

	// The slot FailAnalysis released must now be available to a genuinely
	// new AnalysisID (the failed one itself stays resolved, per this
	// file's one-id-resolves-once design — retrying means minting a new
	// id, not reclaiming the failed one).
	third := base
	third.AnalysisID = base.AnalysisID + "-c"
	res, err := s.ClaimAnalysis(ctx, third)
	if err != nil {
		t.Fatalf("third ClaimAnalysis: %v", err)
	}
	if res.Status != ClaimAccepted {
		t.Errorf("third Status = %q, want %q (budget slot should be free again)", res.Status, ClaimAccepted)
	}
}

func TestFailAnalysis_UnknownIDIsNotFound(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()

	res, err := s.FailAnalysis(ctx, FailAnalysisInput{
		AnalysisID:   fmt.Sprintf("never-claimed-%d", time.Now().UnixNano()),
		GroupID:      1,
		PeriodBucket: "p",
		Version:      1,
		FailedTTL:    time.Hour,
	})
	if err != nil {
		t.Fatalf("FailAnalysis: %v", err)
	}
	if res.Status != FailNotFound {
		t.Errorf("Status = %q, want %q", res.Status, FailNotFound)
	}
}

func TestFailAnalysis_AlreadyCompletedRejectedAndDoesNotDoubleReleaseBudget(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	claim := uniqueClaimInput(t)

	if res, err := s.ClaimAnalysis(ctx, claim); err != nil || res.Status != ClaimAccepted {
		t.Fatalf("ClaimAnalysis: res=%+v err=%v", res, err)
	}
	complete := CompleteAnalysisInput{
		AnalysisID: claim.AnalysisID, Version: claim.Version,
		ResultRef: "ref", ResultVersion: 1, CompletedTTL: time.Hour,
	}
	if res, err := s.CompleteAnalysis(ctx, complete); err != nil || res.Status != CompleteAccepted {
		t.Fatalf("CompleteAnalysis: res=%+v err=%v", res, err)
	}

	fail := FailAnalysisInput{
		AnalysisID: claim.AnalysisID, GroupID: claim.GroupID, PeriodBucket: claim.PeriodBucket,
		Version: claim.Version, FailedTTL: time.Hour,
	}
	res, err := s.FailAnalysis(ctx, fail)
	if err != nil {
		t.Fatalf("FailAnalysis: %v", err)
	}
	if res.Status != FailAlreadyCompleted {
		t.Errorf("Status = %q, want %q", res.Status, FailAlreadyCompleted)
	}

	// A rejected fail-of-a-completed-id must not touch the budget counter
	// a second time.
	got := s.rdb.Get(ctx, giBudgetKey(claim.GroupID, claim.PeriodBucket)).Val()
	if got != "1" {
		t.Errorf("budget counter = %q, want unchanged \"1\"", got)
	}
}

func TestClaimCompleteFail_KeysCarryTTLThroughoutTheLifecycle(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	claim := uniqueClaimInput(t)

	if res, err := s.ClaimAnalysis(ctx, claim); err != nil || res.Status != ClaimAccepted {
		t.Fatalf("ClaimAnalysis: res=%+v err=%v", res, err)
	}
	analysisKey := giAnalysisKey(claim.AnalysisID)
	budgetKey := giBudgetKey(claim.GroupID, claim.PeriodBucket)

	for _, k := range []string{analysisKey, budgetKey} {
		if ttl := s.rdb.TTL(ctx, k).Val(); ttl <= 0 {
			t.Errorf("key %s has no TTL after claim (TTL()=%v)", k, ttl)
		}
	}

	complete := CompleteAnalysisInput{
		AnalysisID: claim.AnalysisID, Version: claim.Version,
		ResultRef: "ref", ResultVersion: 1, CompletedTTL: 2 * time.Hour,
	}
	if res, err := s.CompleteAnalysis(ctx, complete); err != nil || res.Status != CompleteAccepted {
		t.Fatalf("CompleteAnalysis: res=%+v err=%v", res, err)
	}
	if ttl := s.rdb.TTL(ctx, analysisKey).Val(); ttl <= 0 {
		t.Errorf("analysis key has no TTL after complete (TTL()=%v)", ttl)
	}
}

// ── FailAnalysis / ClaimAnalysis / CompleteAnalysis input validation
// (pure, no live Redis needed) ──────────────────────────────────────────────

func TestClaimAnalysisInput_Validate(t *testing.T) {
	valid := ClaimAnalysisInput{
		AnalysisID: "a", GroupID: 1, PeriodBucket: "p",
		Version: 1, BudgetLimit: 1, BudgetTTL: time.Second, PendingTTL: time.Second,
	}
	if err := valid.validate(); err != nil {
		t.Errorf("valid input rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(in ClaimAnalysisInput) ClaimAnalysisInput
	}{
		{"empty analysis id", func(in ClaimAnalysisInput) ClaimAnalysisInput { in.AnalysisID = ""; return in }},
		{"zero group id", func(in ClaimAnalysisInput) ClaimAnalysisInput { in.GroupID = 0; return in }},
		{"empty period bucket", func(in ClaimAnalysisInput) ClaimAnalysisInput { in.PeriodBucket = ""; return in }},
		{"zero version", func(in ClaimAnalysisInput) ClaimAnalysisInput { in.Version = 0; return in }},
		{"zero budget limit", func(in ClaimAnalysisInput) ClaimAnalysisInput { in.BudgetLimit = 0; return in }},
		{"zero budget ttl", func(in ClaimAnalysisInput) ClaimAnalysisInput { in.BudgetTTL = 0; return in }},
		{"zero pending ttl", func(in ClaimAnalysisInput) ClaimAnalysisInput { in.PendingTTL = 0; return in }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.mutate(valid).validate(); err == nil {
				t.Errorf("expected an error for %s, got nil", tc.name)
			}
		})
	}
}

func TestCompleteAnalysisInput_Validate(t *testing.T) {
	valid := CompleteAnalysisInput{
		AnalysisID: "a", Version: 1, ResultRef: "r", ResultVersion: 1, CompletedTTL: time.Second,
	}
	if err := valid.validate(); err != nil {
		t.Errorf("valid input rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(in CompleteAnalysisInput) CompleteAnalysisInput
	}{
		{"empty analysis id", func(in CompleteAnalysisInput) CompleteAnalysisInput { in.AnalysisID = ""; return in }},
		{"zero version", func(in CompleteAnalysisInput) CompleteAnalysisInput { in.Version = 0; return in }},
		{"empty result ref", func(in CompleteAnalysisInput) CompleteAnalysisInput { in.ResultRef = ""; return in }},
		{"oversized result ref", func(in CompleteAnalysisInput) CompleteAnalysisInput {
			big := make([]byte, maxAnalysisResultRefLen+1)
			in.ResultRef = string(big)
			return in
		}},
		{"zero result version", func(in CompleteAnalysisInput) CompleteAnalysisInput { in.ResultVersion = 0; return in }},
		{"zero completed ttl", func(in CompleteAnalysisInput) CompleteAnalysisInput { in.CompletedTTL = 0; return in }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.mutate(valid).validate(); err == nil {
				t.Errorf("expected an error for %s, got nil", tc.name)
			}
		})
	}
}

func TestFailAnalysisInput_Validate(t *testing.T) {
	valid := FailAnalysisInput{
		AnalysisID: "a", GroupID: 1, PeriodBucket: "p", Version: 1, FailedTTL: time.Second,
	}
	if err := valid.validate(); err != nil {
		t.Errorf("valid input rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(in FailAnalysisInput) FailAnalysisInput
	}{
		{"empty analysis id", func(in FailAnalysisInput) FailAnalysisInput { in.AnalysisID = ""; return in }},
		{"zero group id", func(in FailAnalysisInput) FailAnalysisInput { in.GroupID = 0; return in }},
		{"empty period bucket", func(in FailAnalysisInput) FailAnalysisInput { in.PeriodBucket = ""; return in }},
		{"zero version", func(in FailAnalysisInput) FailAnalysisInput { in.Version = 0; return in }},
		{"zero failed ttl", func(in FailAnalysisInput) FailAnalysisInput { in.FailedTTL = 0; return in }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.mutate(valid).validate(); err == nil {
				t.Errorf("expected an error for %s, got nil", tc.name)
			}
		})
	}
}
