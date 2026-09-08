package giservice

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// realGIServiceTestRedis mirrors shared/redisstore/groupintelligence_test.go's
// own realGroupIntelTestRedis(t) helper — localhost:6379, skip cleanly if
// unreachable — duplicated per-package rather than shared cross-module,
// matching that file's own documented precedent for this exact pattern.
func realGIServiceTestRedis(t *testing.T) *redisstore.Store {
	t.Helper()
	addr := "localhost:6379"
	client := redis.NewClient(&redis.Options{Addr: addr, DialTimeout: time.Second})
	if err := client.Ping(context.Background()).Err(); err != nil {
		client.Close()
		t.Skipf("Redis not available: %v", err)
	}
	client.Close()
	return redisstore.New(addr, "", 0, 0, 0)
}

// testService constructs a Service against real Redis, with a nil
// jetstream.JetStream and a zero-value sharedcfg.NATSConfig — Start() (the
// only method reading either) is not exercised by these tests, which call
// observe()/LocalProfile() directly, matching sybil-detection's own lack
// of a JetStream-mocking test harness for the identical reason (no fake
// jetstream.JetStream exists in this codebase to construct a real
// consumer against in a unit test).
func testService(t *testing.T) (*Service, int64) {
	t.Helper()
	store := realGIServiceTestRedis(t)
	cfg := validConfig()
	log := logger.New("error")
	s := New(nil, store, nil, cfg, sharedcfg.NATSConfig{}, log)
	groupID := time.Now().UnixNano()
	return s, groupID
}

func observedEvent(groupID, userID int64, eventID string) models.MessageObservedEvent {
	return models.MessageObservedEvent{
		Envelope:        models.EventEnvelope{EventID: eventID},
		GroupID:         groupID,
		MessageID:       1,
		UserID:          userID,
		OccurredAt:      time.Date(2026, 8, 8, 14, 15, 0, 0, time.UTC), // hour-of-week 334 (Sat*24+14)
		ObservationKind: "created",
		MessageKind:     "text",
	}
}

func TestService_Observe_RecordsAcceptedEventIntoRedis(t *testing.T) {
	s, groupID := testService(t)
	ctx := context.Background()

	s.observe(ctx, observedEvent(groupID, 1001, fmt.Sprintf("evt-%d-a", groupID)))

	wb := windowBucket(time.Date(2026, 8, 8, 14, 15, 0, 0, time.UTC), s.cfg.WindowBucketSize)
	snap, err := s.redis.GIBucketSnapshot(ctx, groupID, wb)
	if err != nil {
		t.Fatalf("GIBucketSnapshot: %v", err)
	}
	if snap["message_count"] != "1" {
		t.Errorf("snap[message_count] = %q, want \"1\"", snap["message_count"])
	}
	if snap["kind:text"] != "1" {
		t.Errorf("snap[kind:text] = %q, want \"1\"", snap["kind:text"])
	}
}

func TestService_Observe_DoesNotCrashOrPanicOnMissingHMACKey(t *testing.T) {
	s, groupID := testService(t)
	s.cfg = validConfig()
	s.cfg.HMACKey = nil // defensive path — see observe()'s own doc comment
	ctx := context.Background()

	// Must not panic; must simply skip.
	s.observe(ctx, observedEvent(groupID, 1001, fmt.Sprintf("evt-%d-nokey", groupID)))

	wb := windowBucket(time.Date(2026, 8, 8, 14, 15, 0, 0, time.UTC), 10*time.Minute)
	snap, err := s.redis.GIBucketSnapshot(ctx, groupID, wb)
	if err != nil {
		t.Fatalf("GIBucketSnapshot: %v", err)
	}
	if len(snap) != 0 {
		t.Errorf("snap = %+v, want empty — skipped event must never reach Redis", snap)
	}
}

func TestService_LocalProfile_AssemblesVolumeMediaMixAndRatiosFromRealRedis(t *testing.T) {
	s, groupID := testService(t)
	ctx := context.Background()

	now := time.Now().UTC()
	e1 := observedEvent(groupID, 2001, fmt.Sprintf("evt-%d-1", groupID))
	e1.OccurredAt = now
	e1.MessageKind = "photo"
	e1.ReplyToMessage = true
	s.observe(ctx, e1)

	e2 := observedEvent(groupID, 2002, fmt.Sprintf("evt-%d-2", groupID))
	e2.OccurredAt = now
	e2.MessageKind = "text"
	e2.IsCommand = true
	s.observe(ctx, e2)

	// An edit of e1 — must not double-count message_count/contributors.
	e1Edit := e1
	e1Edit.Envelope.EventID = fmt.Sprintf("evt-%d-1-edit", groupID)
	e1Edit.ObservationKind = "edited"
	s.observe(ctx, e1Edit)

	profile, err := s.LocalProfile(ctx, groupID)
	if err != nil {
		t.Fatalf("LocalProfile: %v", err)
	}
	if profile.MessageCount != 2 {
		t.Errorf("MessageCount = %d, want 2", profile.MessageCount)
	}
	if profile.EditCount != 1 {
		t.Errorf("EditCount = %d, want 1", profile.EditCount)
	}
	if profile.ContributorCount != 2 {
		t.Errorf("ContributorCount = %d, want 2", profile.ContributorCount)
	}
	if profile.MediaMix["photo"] != 1 || profile.MediaMix["text"] != 1 {
		t.Errorf("MediaMix = %+v, want photo=1 text=1", profile.MediaMix)
	}
	if profile.ReplyCount != 1 {
		t.Errorf("ReplyCount = %d, want 1", profile.ReplyCount)
	}
	if profile.CommandCount != 1 {
		t.Errorf("CommandCount = %d, want 1", profile.CommandCount)
	}
	if len(profile.HourOfWeekCounts) == 0 {
		t.Error("HourOfWeekCounts is empty, want at least one hour bucket recorded")
	}
	if profile.CoverageKnown {
		t.Error("CoverageKnown = true, want false — no botregistry.Store wired in this test (bots=nil)")
	}
}

func TestService_LocalProfile_EmptyForNeverObservedGroup(t *testing.T) {
	s, groupID := testService(t)
	ctx := context.Background()

	profile, err := s.LocalProfile(ctx, groupID)
	if err != nil {
		t.Fatalf("LocalProfile: %v", err)
	}
	if profile.MessageCount != 0 || profile.ContributorCount != 0 || len(profile.MediaMix) != 0 {
		t.Errorf("profile = %+v, want all-zero for a group with no recorded activity", profile)
	}
}
