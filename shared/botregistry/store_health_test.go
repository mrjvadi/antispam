package botregistry

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// TestStore_ReportHealth_MultipleInstancesAggregateAtStoreLevel is the
// botregistry.Store-level counterpart of
// redisstore's TestReportBotHealth_MultipleInstancesSumNotClobber —
// exercised through the public API command-handler/action-worker actually
// call, not the underlying redisstore.Store directly. Two "instances"
// (two different instanceID strings, exactly like two action-worker
// replicas holding the same bot's token — the whole point of horizontal
// scaling) reporting for the same bot ID must both survive in the
// fleet-wide read, matching what WeightedScore/CandidateActionBots select
// on.
func TestStore_ReportHealth_MultipleInstancesAggregateAtStoreLevel(t *testing.T) {
	s := New(nil, realRedisStore(t), nil, time.Minute, logger.Nop())
	ctx := context.Background()
	botID := time.Now().UnixNano()

	if err := s.ReportHealth(ctx, "instance-a", redisstore.BotHealth{BotID: botID, PendingQueue: 3}); err != nil {
		t.Fatalf("ReportHealth instance-a: %v", err)
	}
	if err := s.ReportHealth(ctx, "instance-b", redisstore.BotHealth{BotID: botID, PendingQueue: 5}); err != nil {
		t.Fatalf("ReportHealth instance-b: %v", err)
	}

	h, found, err := s.redis.GetBotHealth(ctx, botID)
	if err != nil {
		t.Fatalf("GetBotHealth: %v", err)
	}
	if !found {
		t.Fatal("expected found=true")
	}
	if h.PendingQueue != 8 {
		t.Errorf("PendingQueue = %d, want 8 (3 from instance-a + 5 from instance-b)", h.PendingQueue)
	}

	score := WeightedScore(h, found)
	wantScore := WeightedScore(redisstore.BotHealth{PendingQueue: 8}, true)
	if score != wantScore {
		t.Errorf("WeightedScore = %v, want %v (score for a true fleet-wide pending of 8)", score, wantScore)
	}
}

// TestStore_ReportFlood_NotClobberedByPlainHealthReports is the
// botregistry.Store-level regression test for the second bug found
// alongside the multi-instance one: FloodUntil must survive any number of
// plain ReportHealth calls (the shape health.go's periodic ticker sends
// every 5s), from any instance, and IsHealthy must see it.
func TestStore_ReportFlood_NotClobberedByPlainHealthReports(t *testing.T) {
	s := New(nil, realRedisStore(t), nil, time.Minute, logger.Nop())
	ctx := context.Background()
	botID := time.Now().UnixNano() + 1

	until := time.Now().Add(time.Minute)
	if err := s.ReportFlood(ctx, botID, until); err != nil {
		t.Fatalf("ReportFlood: %v", err)
	}
	if err := s.ReportHealth(ctx, "instance-a", redisstore.BotHealth{BotID: botID, PendingQueue: 1}); err != nil {
		t.Fatalf("ReportHealth: %v", err)
	}

	h, found, err := s.redis.GetBotHealth(ctx, botID)
	if err != nil {
		t.Fatalf("GetBotHealth: %v", err)
	}
	if !found {
		t.Fatal("expected found=true")
	}
	if h.FloodUntil.IsZero() {
		t.Fatal("FloodUntil was cleared by a plain pending report — clobbering bug regressed")
	}
	if IsHealthy(h, found, time.Now(), 60*time.Second) {
		t.Error("IsHealthy should be false while FloodUntil is still in the future")
	}
}
