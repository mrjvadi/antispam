package botregistry_test

import (
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/botregistry"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

func TestCandidateHas(t *testing.T) {
	c := botregistry.Candidate{CanBan: true, CanMute: false, CanDelete: true, CanRestrict: false}

	tests := []struct {
		cap  botregistry.Capability
		want bool
	}{
		{botregistry.CapNone, true},
		{botregistry.CapBan, true},
		{botregistry.CapMute, false},
		{botregistry.CapDelete, true},
		{botregistry.CapRestrict, false},
	}
	for _, tt := range tests {
		if got := c.Has(tt.cap); got != tt.want {
			t.Errorf("Has(%d): got %v, want %v", tt.cap, got, tt.want)
		}
	}
}

func TestIsHealthy(t *testing.T) {
	now := time.Now()

	t.Run("never reported is healthy", func(t *testing.T) {
		if !botregistry.IsHealthy(redisstore.BotHealth{}, false, now, time.Minute) {
			t.Error("expected a never-reported bot to be treated as healthy")
		}
	})

	t.Run("stale heartbeat is unhealthy", func(t *testing.T) {
		h := redisstore.BotHealth{LastHeartbeat: now.Add(-2 * time.Minute)}
		if botregistry.IsHealthy(h, true, now, time.Minute) {
			t.Error("expected a stale heartbeat to be unhealthy")
		}
	})

	t.Run("fresh heartbeat is healthy", func(t *testing.T) {
		h := redisstore.BotHealth{LastHeartbeat: now.Add(-10 * time.Second)}
		if !botregistry.IsHealthy(h, true, now, time.Minute) {
			t.Error("expected a fresh heartbeat to be healthy")
		}
	})

	t.Run("active FloodWait is unhealthy", func(t *testing.T) {
		h := redisstore.BotHealth{LastHeartbeat: now, FloodUntil: now.Add(30 * time.Second)}
		if botregistry.IsHealthy(h, true, now, time.Minute) {
			t.Error("expected an active FloodWait to be unhealthy")
		}
	})

	t.Run("expired FloodWait is healthy", func(t *testing.T) {
		h := redisstore.BotHealth{LastHeartbeat: now, FloodUntil: now.Add(-30 * time.Second)}
		if !botregistry.IsHealthy(h, true, now, time.Minute) {
			t.Error("expected an expired FloodWait to be healthy")
		}
	})
}

func TestWeightedScore(t *testing.T) {
	t.Run("no health record scores neutral", func(t *testing.T) {
		if got := botregistry.WeightedScore(redisstore.BotHealth{}, false); got != 0 {
			t.Errorf("got %v, want 0", got)
		}
	})

	t.Run("higher pending queue scores worse", func(t *testing.T) {
		low := botregistry.WeightedScore(redisstore.BotHealth{PendingQueue: 1}, true)
		high := botregistry.WeightedScore(redisstore.BotHealth{PendingQueue: 10}, true)
		if !(high > low) {
			t.Errorf("expected higher pending queue to score worse: low=%v high=%v", low, high)
		}
	})

	t.Run("higher error rate scores worse", func(t *testing.T) {
		clean := botregistry.WeightedScore(redisstore.BotHealth{SuccessCount: 100, ErrorCount: 0}, true)
		errorProne := botregistry.WeightedScore(redisstore.BotHealth{SuccessCount: 50, ErrorCount: 50}, true)
		if !(errorProne > clean) {
			t.Errorf("expected higher error rate to score worse: clean=%v errorProne=%v", clean, errorProne)
		}
	})
}
