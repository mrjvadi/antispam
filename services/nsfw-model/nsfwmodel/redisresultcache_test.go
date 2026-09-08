package nsfwmodel_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"image/color"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/redisstore"

	"github.com/mrjvadi/antispamV2/services/nsfw-model/nsfwmodel"
)

// realClassifierTestRedis connects to a real local Redis and skips
// cleanly when one isn't reachable — same convention as
// shared/redisstore/botregistry_visibility_test.go's realVisibilityTestRedis.
func realClassifierTestRedis(t *testing.T) *redisstore.Store {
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

// TestImageClassifier_RedisCacheHitAvoidsRecompute pins the cache-aside
// contract this conversion exists for: once a result is cached under an
// image's SHA-256 hash, Classify must serve it rather than re-running
// heuristic scoring. Proven the same way this project's other cache-aside
// tests prove this without an instrumentable classify call — by seeding
// Redis directly with a result that heuristic scoring on this particular
// (solid blue, unambiguously clean) image would never itself produce, and
// confirming Classify returns that provably-cached answer.
func TestImageClassifier_RedisCacheHitAvoidsRecompute(t *testing.T) {
	redisStore := realClassifierTestRedis(t)
	ctx := context.Background()

	cl := nsfwmodel.NewImageClassifierWithRedis("", 0.85, logger.Nop(), redisStore)
	imgBytes := solidJPEG(color.RGBA{R: 30, G: 80, B: 200, A: 255}, 32, 32) // solid blue — unambiguously clean

	hash := fmt.Sprintf("%x", sha256.Sum256(imgBytes))
	seeded := redisstore.NSFWImageResult{
		NSFW:       true,
		Confidence: 0.999,
		Categories: []redisstore.NSFWCategory{{Label: "nsfw", Score: 0.999}},
	}
	if err := redisStore.SetNSFWResultCache(ctx, hash, seeded, time.Minute); err != nil {
		t.Fatalf("SetNSFWResultCache: %v", err)
	}

	result, err := cl.Classify(ctx, imgBytes)
	if err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if !result.NSFW || result.Confidence != 0.999 {
		t.Fatalf("expected the seeded (provably not heuristically-derived) cached result to be served, got %+v", result)
	}
}

// TestImageClassifier_RedisCacheWriteThrough proves a fresh classification
// populates the shared Redis cache, so a second instance (standing in as
// another replica, via a second *ImageClassifier sharing the same Redis)
// serves the identical result without recomputing.
func TestImageClassifier_RedisCacheWriteThrough(t *testing.T) {
	redisStore := realClassifierTestRedis(t)
	ctx := context.Background()

	replicaA := nsfwmodel.NewImageClassifierWithRedis("", 0.85, logger.Nop(), redisStore)
	replicaB := nsfwmodel.NewImageClassifierWithRedis("", 0.85, logger.Nop(), redisStore)
	imgBytes := solidJPEG(color.RGBA{R: 210, G: 160, B: 110, A: 255}, 64, 64) // skin-tone-like

	want, err := replicaA.Classify(ctx, imgBytes)
	if err != nil {
		t.Fatalf("Classify (replicaA): %v", err)
	}

	got, err := replicaB.Classify(ctx, imgBytes)
	if err != nil {
		t.Fatalf("Classify (replicaB): %v", err)
	}
	if got.NSFW != want.NSFW || got.Confidence != want.Confidence {
		t.Fatalf("expected replicaB to serve replicaA's cached result via Redis, got %+v want %+v", got, want)
	}

	hash := fmt.Sprintf("%x", sha256.Sum256(imgBytes))
	if _, found, err := redisStore.GetNSFWResultCache(ctx, hash); err != nil {
		t.Fatalf("GetNSFWResultCache: %v", err)
	} else if !found {
		t.Fatal("expected replicaA's Classify to have written through to Redis")
	}
}
