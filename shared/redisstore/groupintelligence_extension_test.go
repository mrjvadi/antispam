package redisstore

import (
	"context"
	"fmt"
	"testing"
)

// This file covers plan 060's additive extension to observeEventScript
// (media-mix / reply-command-forward-flag counters, the hour-of-week
// histogram) and the new read-back path in groupintelligence_reads.go.
// groupintelligence_test.go (plan 053) and its own uniqueGIInput(t) helper
// are reused as-is, unmodified — the actual proof this extension is
// additive, not a behavior change, for a caller that predates it.

// TestGIObserveEvent_BackwardCompatible_PreExtensionCallerUnaffected proves
// a caller that never sets any of the plan-060 fields (exactly what
// uniqueGIInput(t) — plan 053's own helper — produces) gets byte-identical
// Status/MessageCount/ContributorCount behavior to before this extension
// existed.
func TestGIObserveEvent_BackwardCompatible_PreExtensionCallerUnaffected(t *testing.T) {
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

	// The new gi:bucket fields should reflect an unset MessageKind/flags:
	// no kind: field, no reply/command/forwarded/inline_bot counters —
	// only message_count, exactly as plan 053 left it.
	snap, err := s.GIBucketSnapshot(ctx, in.GroupID, in.WindowBucket)
	if err != nil {
		t.Fatalf("GIBucketSnapshot: %v", err)
	}
	if snap["message_count"] != "1" {
		t.Errorf("snap[message_count] = %q, want \"1\"", snap["message_count"])
	}
	for _, field := range []string{"edit_count", "reply_count", "command_count", "forwarded_count", "inline_bot_count"} {
		if _, ok := snap[field]; ok {
			t.Errorf("snap[%q] present = %q, want absent for a caller that never set the corresponding flag", field, snap[field])
		}
	}
}

// TestGIObserveEvent_EditedDoesNotDoubleCountMessageOrContributor proves
// plan 011 §6.1's rule: an "edited" observation only advances edit_count,
// never message_count or the contributor set again.
func TestGIObserveEvent_EditedDoesNotDoubleCountMessageOrContributor(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	base := uniqueGIInput(t)

	created := base
	created.EventID = base.EventID + "-created"
	created.ObservationKind = "created"
	created.MessageKind = "text"
	res, err := s.GIObserveEvent(ctx, created)
	if err != nil {
		t.Fatalf("created event: %v", err)
	}
	if res.Status != GIObserveAccepted || res.MessageCount != 1 || res.ContributorCount != 1 {
		t.Fatalf("created event result = %+v, want accepted/1/1", res)
	}

	edited := base
	edited.EventID = base.EventID + "-edited" // distinct event_id: a real edit is a separate NATS publish
	edited.ObservationKind = "edited"
	editRes, err := s.GIObserveEvent(ctx, edited)
	if err != nil {
		t.Fatalf("edited event: %v", err)
	}
	if editRes.Status != GIObserveAccepted {
		t.Errorf("edited Status = %q, want %q", editRes.Status, GIObserveAccepted)
	}
	if editRes.MessageCount != 1 {
		t.Errorf("MessageCount after edit = %d, want unchanged 1", editRes.MessageCount)
	}
	if editRes.ContributorCount != 1 {
		t.Errorf("ContributorCount after edit = %d, want unchanged 1", editRes.ContributorCount)
	}

	snap, err := s.GIBucketSnapshot(ctx, base.GroupID, base.WindowBucket)
	if err != nil {
		t.Fatalf("GIBucketSnapshot: %v", err)
	}
	if snap["message_count"] != "1" {
		t.Errorf("snap[message_count] = %q, want \"1\"", snap["message_count"])
	}
	if snap["edit_count"] != "1" {
		t.Errorf("snap[edit_count] = %q, want \"1\"", snap["edit_count"])
	}
	// The edit must not have touched media mix either.
	if v, ok := snap["kind:text"]; !ok || v != "1" {
		t.Errorf("snap[kind:text] = %q (ok=%v), want \"1\" from the created event only", v, ok)
	}
}

// TestGIObserveEvent_EditedNeverAppliesPerUserCap proves an edit is never
// subject to the per-user cap check (§6.1 gives it no aggregate-signal
// weight to bound in the first place).
func TestGIObserveEvent_EditedNeverAppliesPerUserCap(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	base := uniqueGIInput(t)
	base.PerUserCap = 1

	created := base
	created.EventID = base.EventID + "-created"
	created.ObservationKind = "created"
	if _, err := s.GIObserveEvent(ctx, created); err != nil {
		t.Fatalf("created event: %v", err)
	}

	// This user is already at the cap (1). A second "created" event would
	// be capped, but a series of "edited" events for the same user must
	// all still be accepted, since they never touch the cap counter.
	for i := 0; i < 3; i++ {
		edited := base
		edited.EventID = fmt.Sprintf("%s-edit-%d", base.EventID, i)
		edited.ObservationKind = "edited"
		res, err := s.GIObserveEvent(ctx, edited)
		if err != nil {
			t.Fatalf("edited event %d: %v", i, err)
		}
		if res.Status != GIObserveAccepted {
			t.Errorf("edited event %d Status = %q, want %q (edits never hit the per-user cap)", i, res.Status, GIObserveAccepted)
		}
	}
}

// TestGIObserveEvent_MediaMixAndFlagCounters proves the additive gi:bucket
// fields for media-mix and the reply/command/forwarded/inline-bot flags.
func TestGIObserveEvent_MediaMixAndFlagCounters(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	base := uniqueGIInput(t)

	in1 := base
	in1.EventID = base.EventID + "-a"
	in1.MessageKind = "photo"
	in1.ReplyToMessage = true
	in1.IsForwarded = true
	if _, err := s.GIObserveEvent(ctx, in1); err != nil {
		t.Fatalf("event 1: %v", err)
	}

	in2 := base
	in2.EventID = base.EventID + "-b"
	in2.UserID = base.UserID + 1
	in2.MessageKind = "text"
	in2.IsCommand = true
	in2.IsInlineBot = true
	if _, err := s.GIObserveEvent(ctx, in2); err != nil {
		t.Fatalf("event 2: %v", err)
	}

	snap, err := s.GIBucketSnapshot(ctx, base.GroupID, base.WindowBucket)
	if err != nil {
		t.Fatalf("GIBucketSnapshot: %v", err)
	}
	want := map[string]string{
		"message_count":    "2",
		"kind:photo":       "1",
		"kind:text":        "1",
		"reply_count":      "1",
		"forwarded_count":  "1",
		"command_count":    "1",
		"inline_bot_count": "1",
	}
	for field, wantVal := range want {
		if got := snap[field]; got != wantVal {
			t.Errorf("snap[%q] = %q, want %q", field, got, wantVal)
		}
	}
}

// TestGIObserveEvent_HourOfWeekHistogram proves the additive
// gi:hourbucket:{group_id} histogram, read back via GIHourBuckets.
func TestGIObserveEvent_HourOfWeekHistogram(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	base := uniqueGIInput(t)

	in1 := base
	in1.EventID = base.EventID + "-a"
	in1.HourOfWeek = 42
	if _, err := s.GIObserveEvent(ctx, in1); err != nil {
		t.Fatalf("event 1: %v", err)
	}

	in2 := base
	in2.EventID = base.EventID + "-b"
	in2.UserID = base.UserID + 1
	in2.HourOfWeek = 42
	if _, err := s.GIObserveEvent(ctx, in2); err != nil {
		t.Fatalf("event 2: %v", err)
	}

	in3 := base
	in3.EventID = base.EventID + "-c"
	in3.UserID = base.UserID + 2
	in3.HourOfWeek = 100
	if _, err := s.GIObserveEvent(ctx, in3); err != nil {
		t.Fatalf("event 3: %v", err)
	}

	hours, err := s.GIHourBuckets(ctx, base.GroupID)
	if err != nil {
		t.Fatalf("GIHourBuckets: %v", err)
	}
	if hours[42] != 2 {
		t.Errorf("hours[42] = %d, want 2", hours[42])
	}
	if hours[100] != 1 {
		t.Errorf("hours[100] = %d, want 1", hours[100])
	}
	if len(hours) != 2 {
		t.Errorf("len(hours) = %d, want 2 distinct hour buckets", len(hours))
	}
}

// TestGIObserveEventInput_ValidateRejectsHourOfWeekOutOfRange proves the
// new bound check rejects an out-of-[0,167] HourOfWeek before any Redis
// round trip (no live Redis needed for this one).
func TestGIObserveEventInput_ValidateRejectsHourOfWeekOutOfRange(t *testing.T) {
	base := GIObserveEventInput{
		GroupID: 1, EventID: "e", UserID: 1, HMACKey: []byte("k"), WindowBucket: "w",
		DedupTTL: 1, ActiveTTL: 1, BucketTTL: 1, UsercapTTL: 1, PerUserCap: 1,
	}
	for _, hour := range []int{-1, 168, 1000} {
		in := base
		in.HourOfWeek = hour
		if err := in.validate(); err == nil {
			t.Errorf("HourOfWeek=%d: validate() = nil, want an error", hour)
		}
	}
	for _, hour := range []int{0, 1, 167} {
		in := base
		in.HourOfWeek = hour
		if err := in.validate(); err != nil {
			t.Errorf("HourOfWeek=%d: validate() = %v, want nil", hour, err)
		}
	}
}

// TestGIContributorCount_ReadsBackWhatObserveEventWrote proves
// GIContributorCount independently of GIObserveResult's own
// ContributorCount field — the actual read-back path a future caller
// (services/group-intelligence's profile assembly) uses.
func TestGIContributorCount_ReadsBackWhatObserveEventWrote(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	base := uniqueGIInput(t)

	in1 := base
	in1.EventID = base.EventID + "-a"
	if _, err := s.GIObserveEvent(ctx, in1); err != nil {
		t.Fatalf("event 1: %v", err)
	}
	in2 := base
	in2.EventID = base.EventID + "-b"
	in2.UserID = base.UserID + 1
	if _, err := s.GIObserveEvent(ctx, in2); err != nil {
		t.Fatalf("event 2: %v", err)
	}

	count, err := s.GIContributorCount(ctx, base.GroupID, base.WindowBucket)
	if err != nil {
		t.Fatalf("GIContributorCount: %v", err)
	}
	if count != 2 {
		t.Errorf("GIContributorCount = %d, want 2", count)
	}
}

// TestGIBucketSnapshot_EmptyForUnknownWindow proves an unobserved
// (group_id, window_bucket) pair returns an empty map, not an error.
func TestGIBucketSnapshot_EmptyForUnknownWindow(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	base := uniqueGIInput(t)

	snap, err := s.GIBucketSnapshot(ctx, base.GroupID, base.WindowBucket)
	if err != nil {
		t.Fatalf("GIBucketSnapshot: %v", err)
	}
	if len(snap) != 0 {
		t.Errorf("snap = %+v, want empty for a window with no recorded activity", snap)
	}
}

// TestGIHourBuckets_EmptyForUnknownGroup mirrors the above for the
// hour-of-week histogram.
func TestGIHourBuckets_EmptyForUnknownGroup(t *testing.T) {
	s := realGroupIntelTestRedis(t)
	ctx := context.Background()
	base := uniqueGIInput(t)

	hours, err := s.GIHourBuckets(ctx, base.GroupID)
	if err != nil {
		t.Fatalf("GIHourBuckets: %v", err)
	}
	if len(hours) != 0 {
		t.Errorf("hours = %+v, want empty for a group with no recorded activity", hours)
	}
}
