package botregistry

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/redis/go-redis/v9"
)

// realRedisStore mirrors shared/rulesnapshot's own realRedis(t) helper
// (localhost:6379, skip cleanly if unreachable). pg and pub are left nil —
// RecordVisibilityFacts/GetVisibilityCoverage never touch either, matching
// this package's own existing convention that pub may be nil in tests.
func realRedisStore(t *testing.T) *redisstore.Store {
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

func TestStore_GetVisibilityCoverage_UnrecordedPairNotFound(t *testing.T) {
	s := New(nil, realRedisStore(t), nil, time.Minute, logger.Nop())
	ctx := context.Background()
	botID := time.Now().UnixNano()
	groupID := botID + 3

	_, found, err := s.GetVisibilityCoverage(ctx, botID, groupID, time.Hour)
	if err != nil {
		t.Fatalf("GetVisibilityCoverage on unrecorded pair: %v", err)
	}
	if found {
		t.Error("expected found=false before any RecordVisibilityFacts call")
	}
}

func TestStore_RecordThenGetVisibilityCoverage_FreshAdmin(t *testing.T) {
	s := New(nil, realRedisStore(t), nil, time.Minute, logger.Nop())
	ctx := context.Background()
	botID := time.Now().UnixNano()
	groupID := botID + 4

	if err := s.RecordVisibilityFacts(ctx, botID, groupID, VisibilityFacts{
		CanReadAllGroupMessages: false,
		BotIsAdmin:              true,
	}); err != nil {
		t.Fatalf("RecordVisibilityFacts: %v", err)
	}

	cov, found, err := s.GetVisibilityCoverage(ctx, botID, groupID, time.Hour)
	if err != nil {
		t.Fatalf("GetVisibilityCoverage: %v", err)
	}
	if !found {
		t.Fatal("expected found=true right after RecordVisibilityFacts")
	}
	if cov.VisibilityMode != VisibilityModeAdminFull {
		t.Errorf("VisibilityMode = %q, want %q (fresh + admin)", cov.VisibilityMode, VisibilityModeAdminFull)
	}
	if !cov.BotIsAdmin {
		t.Error("BotIsAdmin = false, want true")
	}
	if cov.PrivacyDisabled {
		t.Error("PrivacyDisabled = true, want false")
	}
	if cov.HistoricalCoverage != HistoricalCoverageSinceFeatureEnabledOnly {
		t.Errorf("HistoricalCoverage = %q, want %q", cov.HistoricalCoverage, HistoricalCoverageSinceFeatureEnabledOnly)
	}
	if cov.DeletionCoverage != DeletionCoverageUnavailable {
		t.Errorf("DeletionCoverage = %q, want %q (no deletion-tracking pipeline in this sub-step)",
			cov.DeletionCoverage, DeletionCoverageUnavailable)
	}
	if cov.StartedAt.IsZero() || cov.LastObservedAt.IsZero() {
		t.Error("StartedAt/LastObservedAt should be set after a real write")
	}
}

func TestStore_GetVisibilityCoverage_StaleRecordIsUnknown(t *testing.T) {
	s := New(nil, realRedisStore(t), nil, time.Minute, logger.Nop())
	ctx := context.Background()
	botID := time.Now().UnixNano()
	groupID := botID + 5

	// Record a fact stamped far in the past so a short staleAfter treats it
	// as no longer trustworthy — even though the underlying facts say
	// "admin, privacy disabled," a consumer must see "unknown", never a
	// guess built from old data (plan 011 §4.3's own rule).
	if err := s.redis.SetBotVisibilityFacts(ctx, botID, groupID, redisstore.VisibilityFactsInput{
		CanReadAllGroupMessages: true,
		BotIsAdmin:              true,
		ObservedAt:              time.Now().Add(-24 * time.Hour),
	}); err != nil {
		t.Fatalf("seed SetBotVisibilityFacts: %v", err)
	}

	cov, found, err := s.GetVisibilityCoverage(ctx, botID, groupID, time.Minute)
	if err != nil {
		t.Fatalf("GetVisibilityCoverage: %v", err)
	}
	if !found {
		t.Fatal("expected found=true — a record exists, it's just stale")
	}
	if cov.VisibilityMode != VisibilityModeUnknown {
		t.Errorf("VisibilityMode = %q, want %q for a record older than staleAfter", cov.VisibilityMode, VisibilityModeUnknown)
	}
}
