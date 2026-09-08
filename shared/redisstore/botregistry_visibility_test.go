package redisstore

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// realVisibilityTestRedis mirrors shared/rulesnapshot's own realRedis(t)
// helper (localhost:6379, skip cleanly if unreachable) — this package can't
// import that one directly since it lives in a different package/module
// path, so it's duplicated here rather than exported cross-package for a
// single test helper.
func realVisibilityTestRedis(t *testing.T) *Store {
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

func TestBotVisibilityFacts_RoundTripsAndPreservesStartedAt(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	// Unique IDs per run so repeated test executions never collide on a
	// leftover key from a previous run.
	botID := time.Now().UnixNano()
	groupID := botID + 1

	firstObserved := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := s.SetBotVisibilityFacts(ctx, botID, groupID, VisibilityFactsInput{
		CanReadAllGroupMessages: false,
		BotIsAdmin:              false,
		ObservedAt:              firstObserved,
	}); err != nil {
		t.Fatalf("first SetBotVisibilityFacts: %v", err)
	}

	rec, found, err := s.GetBotVisibilityFacts(ctx, botID, groupID)
	if err != nil {
		t.Fatalf("GetBotVisibilityFacts after first write: %v", err)
	}
	if !found {
		t.Fatal("expected found=true after a write")
	}
	if !rec.StartedAt.Equal(firstObserved) {
		t.Errorf("StartedAt = %v, want %v", rec.StartedAt, firstObserved)
	}
	if !rec.LastObservedAt.Equal(firstObserved) {
		t.Errorf("LastObservedAt = %v, want %v", rec.LastObservedAt, firstObserved)
	}
	if rec.BotIsAdmin || rec.CanReadAllGroupMessages {
		t.Errorf("expected both facts false on first write, got BotIsAdmin=%v CanReadAllGroupMessages=%v",
			rec.BotIsAdmin, rec.CanReadAllGroupMessages)
	}

	secondObserved := time.Now().Truncate(time.Second)
	if err := s.SetBotVisibilityFacts(ctx, botID, groupID, VisibilityFactsInput{
		CanReadAllGroupMessages: true,
		BotIsAdmin:              true,
		ObservedAt:              secondObserved,
	}); err != nil {
		t.Fatalf("second SetBotVisibilityFacts: %v", err)
	}

	rec2, found2, err := s.GetBotVisibilityFacts(ctx, botID, groupID)
	if err != nil {
		t.Fatalf("GetBotVisibilityFacts after second write: %v", err)
	}
	if !found2 {
		t.Fatal("expected found=true after a second write")
	}
	if !rec2.StartedAt.Equal(firstObserved) {
		t.Errorf("StartedAt after second write = %v, want unchanged %v (versioned: first-observed must be preserved)",
			rec2.StartedAt, firstObserved)
	}
	if !rec2.LastObservedAt.Equal(secondObserved) {
		t.Errorf("LastObservedAt after second write = %v, want advanced to %v", rec2.LastObservedAt, secondObserved)
	}
	if !rec2.BotIsAdmin || !rec2.CanReadAllGroupMessages {
		t.Errorf("expected both facts true after second write, got BotIsAdmin=%v CanReadAllGroupMessages=%v",
			rec2.BotIsAdmin, rec2.CanReadAllGroupMessages)
	}
}

func TestBotVisibilityFacts_GetOnUnknownPairReportsNotFound(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	botID := time.Now().UnixNano()
	groupID := botID + 2

	_, found, err := s.GetBotVisibilityFacts(ctx, botID, groupID)
	if err != nil {
		t.Fatalf("GetBotVisibilityFacts on unknown pair: %v", err)
	}
	if found {
		t.Error("expected found=false for a (bot,group) pair that was never recorded")
	}
}
