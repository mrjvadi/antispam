package redisstore

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// realHealthTestRedis mirrors realIngressTestRedis's own
// localhost:6379-or-skip-cleanly pattern (see that helper's comment for why
// this is duplicated per-file rather than shared).
func realHealthTestRedis(t *testing.T) *Store {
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

// TestReportBotHealth_MultipleInstancesSumNotClobber is the regression test
// for the 2026-09-07 bug: two "instances" (simulated by two different
// instanceID values, exactly like two action-worker replicas holding the
// same bot's token) each reporting their own PendingQueue for the SAME bot
// ID must both survive in the fleet-wide aggregate GetBotHealth returns,
// instead of the second report silently discarding the first's
// contribution.
func TestReportBotHealth_MultipleInstancesSumNotClobber(t *testing.T) {
	s := realHealthTestRedis(t)
	ctx := context.Background()
	botID := time.Now().UnixNano()

	if err := s.ReportBotHealth(ctx, "instance-a", BotHealth{BotID: botID, PendingQueue: 2, SuccessCount: 10, ErrorCount: 1}); err != nil {
		t.Fatalf("report instance-a: %v", err)
	}
	if err := s.ReportBotHealth(ctx, "instance-b", BotHealth{BotID: botID, PendingQueue: 7, SuccessCount: 3, ErrorCount: 2}); err != nil {
		t.Fatalf("report instance-b: %v", err)
	}

	h, found, err := s.GetBotHealth(ctx, botID)
	if err != nil {
		t.Fatalf("GetBotHealth: %v", err)
	}
	if !found {
		t.Fatal("expected found=true after two live instance reports")
	}
	if h.PendingQueue != 9 {
		t.Errorf("PendingQueue = %d, want 9 (2 from instance-a + 7 from instance-b, summed)", h.PendingQueue)
	}
	if h.SuccessCount != 13 {
		t.Errorf("SuccessCount = %d, want 13", h.SuccessCount)
	}
	if h.ErrorCount != 3 {
		t.Errorf("ErrorCount = %d, want 3", h.ErrorCount)
	}

	// instance-a reports again (its own periodic tick) — this must update
	// ONLY its own contribution, not add a third reporter or lose
	// instance-b's still-live number.
	if err := s.ReportBotHealth(ctx, "instance-a", BotHealth{BotID: botID, PendingQueue: 20}); err != nil {
		t.Fatalf("re-report instance-a: %v", err)
	}
	h, found, err = s.GetBotHealth(ctx, botID)
	if err != nil {
		t.Fatalf("GetBotHealth after re-report: %v", err)
	}
	if !found {
		t.Fatal("expected found=true after re-report")
	}
	if h.PendingQueue != 27 {
		t.Errorf("PendingQueue after re-report = %d, want 27 (20 from instance-a + 7 still-live from instance-b)", h.PendingQueue)
	}
}

// TestReportBotHealth_LatencyIsAveragedAcrossInstances covers the one
// aggregate field that isn't a plain sum.
func TestReportBotHealth_LatencyIsAveragedAcrossInstances(t *testing.T) {
	s := realHealthTestRedis(t)
	ctx := context.Background()
	botID := time.Now().UnixNano() + 1

	if err := s.ReportBotHealth(ctx, "instance-a", BotHealth{BotID: botID, LatencyMs: 100}); err != nil {
		t.Fatalf("report instance-a: %v", err)
	}
	if err := s.ReportBotHealth(ctx, "instance-b", BotHealth{BotID: botID, LatencyMs: 300}); err != nil {
		t.Fatalf("report instance-b: %v", err)
	}

	h, found, err := s.GetBotHealth(ctx, botID)
	if err != nil {
		t.Fatalf("GetBotHealth: %v", err)
	}
	if !found {
		t.Fatal("expected found=true")
	}
	if h.LatencyMs != 200 {
		t.Errorf("LatencyMs = %v, want 200 (average of 100 and 300)", h.LatencyMs)
	}
}

// TestReportBotHealth_ExpiredInstanceExcludedAndPruned verifies a dead
// instance's number stops being counted once its short TTL passes, and
// that GetBotHealth self-prunes the stale member from the instances set
// rather than letting it accumulate forever.
func TestReportBotHealth_ExpiredInstanceExcludedAndPruned(t *testing.T) {
	s := realHealthTestRedis(t)
	ctx := context.Background()
	botID := time.Now().UnixNano() + 2

	// Seed a "stale" instance directly with a very short TTL (avoids
	// paying the real 20s instanceHealthTTL in this test).
	const shortTTLMs = int64(50)
	err := reportBotHealthScript.Run(ctx, s.rdb,
		[]string{botHealthInstancesKey(botID), botHealthInstanceKey(botID, "stale")},
		"stale", shortTTLMs, time.Now().Unix(), 5, 0.0, int64(0), int64(0), 0,
	).Err()
	if err != nil {
		t.Fatalf("seed stale instance: %v", err)
	}

	if err := s.ReportBotHealth(ctx, "live", BotHealth{BotID: botID, PendingQueue: 3}); err != nil {
		t.Fatalf("report live instance: %v", err)
	}

	// Sanity check before expiry: both instances count.
	h, found, err := s.GetBotHealth(ctx, botID)
	if err != nil {
		t.Fatalf("GetBotHealth before expiry: %v", err)
	}
	if !found || h.PendingQueue != 8 {
		t.Fatalf("before expiry: PendingQueue = %d found=%v, want 8 true", h.PendingQueue, found)
	}

	time.Sleep(200 * time.Millisecond) // let "stale" expire

	h, found, err = s.GetBotHealth(ctx, botID)
	if err != nil {
		t.Fatalf("GetBotHealth after expiry: %v", err)
	}
	if !found {
		t.Fatal("expected found=true — the live instance is still reporting")
	}
	if h.PendingQueue != 3 {
		t.Errorf("PendingQueue after expiry = %d, want 3 (stale instance's 5 must be excluded)", h.PendingQueue)
	}

	members, err := s.rdb.SMembers(ctx, botHealthInstancesKey(botID)).Result()
	if err != nil {
		t.Fatalf("SMembers: %v", err)
	}
	for _, m := range members {
		if m == "stale" {
			t.Error("expired instance was not pruned from the instances set")
		}
	}
}

// TestReportBotFlood_SeparateFromPendingReports is the regression test for
// the second bug found alongside the multi-instance one: FloodUntil used
// to live in the same per-report hash as PendingQueue, so it got silently
// zeroed by the very next plain pending report (the periodic 5s ticker
// never sets FloodUntil). ReportBotFlood's own bot-wide key must survive
// any number of ReportBotHealth calls, from any instance.
func TestReportBotFlood_SeparateFromPendingReports(t *testing.T) {
	s := realHealthTestRedis(t)
	ctx := context.Background()
	botID := time.Now().UnixNano() + 3

	until := time.Now().Add(time.Minute).Truncate(time.Second)
	if err := s.ReportBotFlood(ctx, botID, until); err != nil {
		t.Fatalf("ReportBotFlood: %v", err)
	}

	// Simulate several plain pending reports, from multiple instances,
	// exactly the shape health.go's ticker sends every 5s.
	if err := s.ReportBotHealth(ctx, "instance-a", BotHealth{BotID: botID, PendingQueue: 1}); err != nil {
		t.Fatalf("report instance-a: %v", err)
	}
	if err := s.ReportBotHealth(ctx, "instance-b", BotHealth{BotID: botID, PendingQueue: 4}); err != nil {
		t.Fatalf("report instance-b: %v", err)
	}

	h, found, err := s.GetBotHealth(ctx, botID)
	if err != nil {
		t.Fatalf("GetBotHealth: %v", err)
	}
	if !found {
		t.Fatal("expected found=true")
	}
	if h.FloodUntil.IsZero() {
		t.Fatal("FloodUntil was cleared by a plain pending report — clobbering bug regressed")
	}
	if h.FloodUntil.Unix() != until.Unix() {
		t.Errorf("FloodUntil = %v, want %v", h.FloodUntil, until)
	}
	if h.PendingQueue != 5 {
		t.Errorf("PendingQueue = %d, want 5 (still summed correctly alongside the flood record)", h.PendingQueue)
	}
}

// TestReportBotFlood_AlreadyExpiredIsNoop guards ReportBotFlood's own
// early return: a caller passing an "until" already in the past (e.g. a
// stale/delayed retry) must not write a record at all, since a
// zero/negative TTL PSET would otherwise behave unpredictably across
// Redis-compatible servers.
func TestReportBotFlood_AlreadyExpiredIsNoop(t *testing.T) {
	s := realHealthTestRedis(t)
	ctx := context.Background()
	botID := time.Now().UnixNano() + 4

	if err := s.ReportBotFlood(ctx, botID, time.Now().Add(-time.Minute)); err != nil {
		t.Fatalf("ReportBotFlood: %v", err)
	}

	_, found, err := s.GetBotHealth(ctx, botID)
	if err != nil {
		t.Fatalf("GetBotHealth: %v", err)
	}
	if found {
		t.Error("expected found=false — an already-expired flood report must not create a record")
	}
}

// TestGetBotHealth_NeverReportedNotFound is the baseline "nothing here"
// case: a bot ID no instance has ever reported for.
func TestGetBotHealth_NeverReportedNotFound(t *testing.T) {
	s := realHealthTestRedis(t)
	ctx := context.Background()
	botID := time.Now().UnixNano() + 5

	h, found, err := s.GetBotHealth(ctx, botID)
	if err != nil {
		t.Fatalf("GetBotHealth: %v", err)
	}
	if found {
		t.Error("expected found=false for a bot that never reported")
	}
	if h.PendingQueue != 0 {
		t.Errorf("PendingQueue = %d, want 0", h.PendingQueue)
	}
}

// TestHeartbeat_UpdatesLivenessOnlyForItsOwnInstance verifies Heartbeat
// (the liveness-only sibling of ReportBotHealth) registers its instance
// and advances the aggregate's LastHeartbeat without disturbing another
// live instance's PendingQueue.
func TestHeartbeat_UpdatesLivenessOnlyForItsOwnInstance(t *testing.T) {
	s := realHealthTestRedis(t)
	ctx := context.Background()
	botID := time.Now().UnixNano() + 6

	if err := s.ReportBotHealth(ctx, "instance-a", BotHealth{BotID: botID, PendingQueue: 4}); err != nil {
		t.Fatalf("report instance-a: %v", err)
	}
	if err := s.Heartbeat(ctx, "instance-b", botID); err != nil {
		t.Fatalf("heartbeat instance-b: %v", err)
	}

	h, found, err := s.GetBotHealth(ctx, botID)
	if err != nil {
		t.Fatalf("GetBotHealth: %v", err)
	}
	if !found {
		t.Fatal("expected found=true")
	}
	if h.PendingQueue != 4 {
		t.Errorf("PendingQueue = %d, want 4 (instance-b's heartbeat-only report must contribute 0 pending)", h.PendingQueue)
	}
	if h.LastHeartbeat.IsZero() {
		t.Error("expected a non-zero LastHeartbeat after Heartbeat")
	}
}
