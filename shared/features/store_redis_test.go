package features

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// realFeaturesTestMongo connects to a real local Mongo and skips cleanly
// when one isn't reachable — same convention as
// shared/mongostore/messagearchivequery_test.go's realStoreForQueryTest.
func realFeaturesTestMongo(t *testing.T) *mongostore.Store {
	t.Helper()
	uri := "mongodb://localhost:27017"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		t.Skipf("Mongo not available — run: docker compose up mongo: %v", err)
	}
	if err := client.Ping(ctx, nil); err != nil {
		_ = client.Disconnect(ctx)
		t.Skipf("Mongo not available — run: docker compose up mongo: %v", err)
	}

	dbName := "antispam_features_store_test"
	probeErr := client.Database(dbName).Collection("_probe").FindOne(ctx, map[string]any{}).Err()
	if probeErr != nil && probeErr != mongo.ErrNoDocuments {
		_ = client.Disconnect(ctx)
		t.Skipf("Mongo present but not usable (auth or other restriction): %v", probeErr)
	}

	t.Cleanup(func() {
		_ = client.Database(dbName).Drop(context.Background())
		_ = client.Disconnect(context.Background())
	})

	store, err := mongostore.New(context.Background(), uri, dbName)
	if err != nil {
		t.Fatalf("mongostore.New: %v", err)
	}
	return store
}

// realFeaturesTestRedis connects to a real local Redis and skips cleanly
// when one isn't reachable — mirrors
// shared/redisstore/botregistry_visibility_test.go's realVisibilityTestRedis.
func realFeaturesTestRedis(t *testing.T) *redisstore.Store {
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

// TestStoreWithRedis_HitAvoidsMongoRefetch pins the cache-aside contract
// this file exists to add: once a Redis cache entry exists, IsEnabled must
// serve it rather than re-querying Mongo. Proven the same way this
// package's other tests prove cache behavior without a mockable Mongo
// client — by mutating the underlying Mongo document directly (bypassing
// Store entirely) after the cache is warm, and confirming Store keeps
// answering from the (now provably stale, therefore cache-sourced) Redis
// copy until the cache is invalidated or expires.
func TestStoreWithRedis_HitAvoidsMongoRefetch(t *testing.T) {
	mongo := realFeaturesTestMongo(t)
	redis := realFeaturesTestRedis(t)
	ctx := context.Background()
	log := logger.Nop()

	s := NewStoreWithRedis(mongo, redis, log)

	// Nothing disabled yet.
	if !s.IsEnabled(ctx, Tabchi) {
		t.Fatal("expected Tabchi enabled before anything is disabled")
	}

	// Disable it — this also warms the Redis cache via loadDisabled's
	// write-through on the miss it just produced (SetEnabled invalidates,
	// so the very next read is a clean Redis miss that re-fetches from
	// Mongo and populates Redis).
	if err := s.SetEnabled(ctx, Tabchi, false, 1); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	if s.IsEnabled(ctx, Tabchi) {
		t.Fatal("expected Tabchi disabled immediately after SetEnabled(false)")
	}

	// Now mutate Mongo directly, bypassing Store/SetEnabled entirely, so
	// no invalidation happens. If IsEnabled still reports "enabled" after
	// this, it proves the answer came from Redis, not a fresh Mongo read.
	if err := mongo.SetGlobalFeatureDisabled(ctx, string(Tabchi), false, 1); err != nil {
		t.Fatalf("direct Mongo mutation: %v", err)
	}
	if s.IsEnabled(ctx, Tabchi) {
		t.Fatal("expected the cached (stale) disabled=true answer to still be served from Redis, proving the cache hit skipped Mongo")
	}

	// Clearing the cache (what SetEnabled does internally) makes the next
	// read see Mongo's real current value.
	if err := redis.ClearGlobalFeaturesCache(ctx); err != nil {
		t.Fatalf("ClearGlobalFeaturesCache: %v", err)
	}
	if !s.IsEnabled(ctx, Tabchi) {
		t.Fatal("expected Tabchi enabled again after cache invalidation exposes Mongo's real current value")
	}
}

// TestStoreWithRedis_SetEnabledInvalidatesForOtherReplicas proves the
// fleet-wide convergence property this whole conversion exists for: a
// second Store instance (standing in for another replica) sees a flip
// made through the first Store's SetEnabled on its very next read, not
// after riding out cacheTTL.
func TestStoreWithRedis_SetEnabledInvalidatesForOtherReplicas(t *testing.T) {
	mongo := realFeaturesTestMongo(t)
	redis := realFeaturesTestRedis(t)
	ctx := context.Background()
	log := logger.Nop()

	replicaA := NewStoreWithRedis(mongo, redis, log)
	replicaB := NewStoreWithRedis(mongo, redis, log)

	if !replicaB.IsEnabled(ctx, Lottery) {
		t.Fatal("expected Lottery enabled before anything is disabled")
	}
	// Warm replicaB's local fallback cache/Redis so we know a stale
	// answer would otherwise be readily available if invalidation didn't
	// work.
	if err := replicaA.SetEnabled(ctx, Lottery, false, 1); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	if replicaB.IsEnabled(ctx, Lottery) {
		t.Fatal("expected replicaB to see Lottery disabled on its very next read, not after cacheTTL")
	}

	if err := replicaA.SetEnabled(ctx, Lottery, true, 1); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	if !replicaB.IsEnabled(ctx, Lottery) {
		t.Fatal("expected replicaB to see Lottery re-enabled on its very next read")
	}
}
