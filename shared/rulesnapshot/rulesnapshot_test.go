package rulesnapshot_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/ruledsl"
	"github.com/mrjvadi/antispamV2/shared/rulesnapshot"
)

func realRedis(t *testing.T) *redisstore.Store {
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

// unreachableMongo returns a Store whose construction succeeds (the Mongo
// driver connects lazily) but whose first real query fails — used to
// exercise RefreshSnapshot's "Mongo unreachable, existing snapshot left
// untouched" path without needing a real Mongo instance anywhere.
func unreachableMongo(t *testing.T) *mongostore.Store {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	store, err := mongostore.New(ctx, "mongodb://127.0.0.1:1/nonexistent?connectTimeoutMS=500&serverSelectionTimeoutMS=500", "test")
	if err != nil {
		t.Fatalf("mongostore.New (lazy connect) unexpectedly failed: %v", err)
	}
	return store
}

func TestLoadCompiledSnapshot_RoundTripsFromRedisAlone(t *testing.T) {
	rdb := realRedis(t)
	groupID := time.Now().UnixNano()

	docs := []ruledsl.Doc{{
		ID: "test-rule", Version: 1, Priority: 10,
		When:    mustNode(t, `{"field":"message_type","op":"eq","value":"text"}`),
		Finding: ruledsl.FindingSpec{Type: "spam", BaseSeverity: 1},
	}}
	data, err := json.Marshal(docs)
	if err != nil {
		t.Fatalf("marshal fixture docs: %v", err)
	}

	ctx := context.Background()
	if err := rdb.SetRuleSnapshot(ctx, groupID, 1, data, time.Minute); err != nil {
		t.Fatalf("seed SetRuleSnapshot: %v", err)
	}
	if err := rdb.SetActiveRuleVersion(ctx, groupID, 1, time.Minute); err != nil {
		t.Fatalf("seed SetActiveRuleVersion: %v", err)
	}
	t.Cleanup(func() {
		_ = rdb.InvalidateRuleSnapshot(ctx, groupID, 1)
	})

	store := rulesnapshot.New(nil, rdb) // Mongo is never touched by LoadCompiledSnapshot
	rs, version, found, err := store.LoadCompiledSnapshot(ctx, groupID, ruledsl.DefaultLimits())
	if err != nil {
		t.Fatalf("LoadCompiledSnapshot: %v", err)
	}
	if !found {
		t.Fatal("expected found=true")
	}
	if version != 1 {
		t.Errorf("version = %d, want 1", version)
	}
	if rs.Len() != 1 {
		t.Fatalf("expected 1 compiled rule, got %d", rs.Len())
	}

	findings := rs.Evaluate(ruledsl.PipelineContext{MessageType: "text"})
	if len(findings) != 1 {
		t.Errorf("expected the recompiled rule to actually match, got %d findings", len(findings))
	}
}

func TestLoadCompiledSnapshot_CleanMissReturnsFoundFalse(t *testing.T) {
	rdb := realRedis(t)
	groupID := time.Now().UnixNano() // a fresh, never-seeded group id

	store := rulesnapshot.New(nil, rdb)
	rs, _, found, err := store.LoadCompiledSnapshot(context.Background(), groupID, ruledsl.DefaultLimits())
	if err != nil {
		t.Fatalf("LoadCompiledSnapshot: %v", err)
	}
	if found {
		t.Error("expected found=false for a never-seeded group")
	}
	if rs != nil {
		t.Error("expected a nil CompiledRuleSet on a miss")
	}
}

// TestRefreshSnapshot_MongoFailureLeavesExistingSnapshotUntouched is this
// plan's single most important correctness guarantee: a Mongo read
// failure during RefreshSnapshot must never clear or corrupt whatever
// snapshot Redis already has — the whole point of "last known good."
func TestRefreshSnapshot_MongoFailureLeavesExistingSnapshotUntouched(t *testing.T) {
	rdb := realRedis(t)
	groupID := time.Now().UnixNano()

	seedDocs := []ruledsl.Doc{{
		ID: "seed-rule", Version: 1, Priority: 10,
		When:    mustNode(t, `{"field":"message_type","op":"eq","value":"text"}`),
		Finding: ruledsl.FindingSpec{Type: "spam", BaseSeverity: 1},
	}}
	seedData, err := json.Marshal(seedDocs)
	if err != nil {
		t.Fatalf("marshal seed docs: %v", err)
	}

	ctx := context.Background()
	if err := rdb.SetRuleSnapshot(ctx, groupID, 1, seedData, time.Minute); err != nil {
		t.Fatalf("seed SetRuleSnapshot: %v", err)
	}
	if err := rdb.SetActiveRuleVersion(ctx, groupID, 1, time.Minute); err != nil {
		t.Fatalf("seed SetActiveRuleVersion: %v", err)
	}
	t.Cleanup(func() {
		_ = rdb.InvalidateRuleSnapshot(ctx, groupID, 1)
	})

	store := rulesnapshot.New(unreachableMongo(t), rdb)
	refreshCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, _, err = store.RefreshSnapshot(refreshCtx, groupID, ruledsl.DefaultLimits(), time.Minute)
	if err == nil {
		t.Fatal("expected RefreshSnapshot to fail against an unreachable Mongo, got nil error")
	}

	// The seeded snapshot must still be exactly what it was.
	rs, version, found, err := store.LoadCompiledSnapshot(ctx, groupID, ruledsl.DefaultLimits())
	if err != nil {
		t.Fatalf("LoadCompiledSnapshot after failed refresh: %v", err)
	}
	if !found {
		t.Fatal("expected the pre-seeded snapshot to still be found after a failed refresh")
	}
	if version != 1 {
		t.Errorf("version = %d, want the untouched seed version 1", version)
	}
	if rs.Len() != 1 {
		t.Fatalf("expected the untouched seed rule set (1 rule), got %d", rs.Len())
	}
}

func mustNode(t *testing.T, raw string) ruledsl.Node {
	t.Helper()
	var n ruledsl.Node
	if err := json.Unmarshal([]byte(raw), &n); err != nil {
		t.Fatalf("mustNode: %v", err)
	}
	return n
}
