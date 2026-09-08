package redisstore

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestNSFWResultCache_RoundTripAndMiss pins the basic cache-aside contract
// nsfw-model's ImageClassifier relies on to skip a re-classification on a
// hit.
func TestNSFWResultCache_RoundTripAndMiss(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	hash := fmt.Sprintf("test-hash-%d", time.Now().UnixNano())

	if _, found, err := s.GetNSFWResultCache(ctx, hash); err != nil {
		t.Fatalf("GetNSFWResultCache (before any set): %v", err)
	} else if found {
		t.Fatal("expected found=false for a never-cached image hash")
	}

	want := NSFWImageResult{
		NSFW:       true,
		Confidence: 0.93,
		Categories: []NSFWCategory{{Label: "nsfw", Score: 0.93}, {Label: "safe", Score: 0.07}},
	}
	if err := s.SetNSFWResultCache(ctx, hash, want, time.Minute); err != nil {
		t.Fatalf("SetNSFWResultCache: %v", err)
	}
	got, found, err := s.GetNSFWResultCache(ctx, hash)
	if err != nil {
		t.Fatalf("GetNSFWResultCache (after set): %v", err)
	}
	if !found {
		t.Fatal("expected found=true after SetNSFWResultCache")
	}
	if got.NSFW != want.NSFW || got.Confidence != want.Confidence || len(got.Categories) != len(want.Categories) {
		t.Fatalf("expected %+v, got %+v", want, got)
	}
}

// TestNSFWResultCache_TTLExpiryReFetches proves the TTL actually expires
// so an image's classification isn't cached forever.
func TestNSFWResultCache_TTLExpiryReFetches(t *testing.T) {
	s := realVisibilityTestRedis(t)
	ctx := context.Background()
	hash := fmt.Sprintf("test-hash-%d", time.Now().UnixNano()+1)

	if err := s.SetNSFWResultCache(ctx, hash, NSFWImageResult{NSFW: false, Confidence: 0.1}, time.Second); err != nil {
		t.Fatalf("SetNSFWResultCache: %v", err)
	}
	if _, found, err := s.GetNSFWResultCache(ctx, hash); err != nil {
		t.Fatalf("GetNSFWResultCache (before expiry): %v", err)
	} else if !found {
		t.Fatal("expected found=true immediately after set, before the TTL elapses")
	}

	time.Sleep(1200 * time.Millisecond)

	if _, found, err := s.GetNSFWResultCache(ctx, hash); err != nil {
		t.Fatalf("GetNSFWResultCache (after expiry): %v", err)
	} else if found {
		t.Fatal("expected found=false after the TTL elapsed — the cache did not actually expire the entry")
	}
}
