package redisstore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/redis/go-redis/v9"
)

// nsfwresultcache.go caches nsfw-model's ImageClassifier.Classify result,
// keyed by the SHA-256 of the raw image bytes — previously an in-process
// sync.RWMutex + map[string]cacheEntry with a 5-minute TTL and its own
// background eviction goroutine, one independent copy per horizontally-
// scaled nsfw-model instance.
//
// Unlike this file's shared/features or userbot-accounts cousins, this is
// not a correctness/convergence fix: Classify is a pure, deterministic
// function of the image bytes alone (same bytes always produce the same
// classification, on any instance), so no two replicas could ever
// disagree — there was never a divergence risk here. This conversion is a
// pure cost optimization: the same viral image forwarded across many
// groups was previously re-classified from scratch (heuristic scoring,
// plus a real ONNX inference call when NSFW_ONNX_ENDPOINT is configured —
// see classifier.go's own doc comment) by every single instance that
// happened to see a copy of it, instead of once fleet-wide.
//
// NSFWImageResult/NSFWCategory intentionally mirror nsfwmodel.ImageResult/
// Category's fields rather than importing that package — this package
// (shared/redisstore) must not depend on a service package, the same
// reasoning recentfeatures.go's own MessageFeatures already follows for
// message-analyzer's per-message feature signature. nsfw-model converts
// to/from its own ImageResult at the call site.
type NSFWCategory struct {
	Label string  `json:"l"`
	Score float64 `json:"s"`
}

type NSFWImageResult struct {
	NSFW       bool           `json:"n"`
	Confidence float64        `json:"c"`
	Categories []NSFWCategory `json:"cat,omitempty"`
}

func nsfwResultCacheKey(imageHash string) string {
	return "nsfw:result:" + imageHash
}

// GetNSFWResultCache returns the cached classification for an image hash
// (found=false, no error, on a cache miss — including a key that never
// existed and one that has since expired).
func (s *Store) GetNSFWResultCache(ctx context.Context, imageHash string) (result NSFWImageResult, found bool, err error) {
	v, err := getScript.Run(ctx, s.rdb, []string{nsfwResultCacheKey(imageHash)}).Text()
	if err == redis.Nil {
		return NSFWImageResult{}, false, nil
	}
	if err != nil {
		return NSFWImageResult{}, false, err
	}
	if err := json.Unmarshal([]byte(v), &result); err != nil {
		return NSFWImageResult{}, false, err
	}
	return result, true, nil
}

// SetNSFWResultCache populates the cache for an image hash with a fresh
// ttl window — the caller passes the same 5-minute TTL the in-process
// cache used, so behavior is unchanged apart from now being shared
// fleet-wide.
func (s *Store) SetNSFWResultCache(ctx context.Context, imageHash string, result NSFWImageResult, ttl time.Duration) error {
	blob, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = setWithTTLScript.Run(ctx, s.rdb, []string{nsfwResultCacheKey(imageHash)}, blob, int(ttl.Seconds())).Result()
	return err
}
