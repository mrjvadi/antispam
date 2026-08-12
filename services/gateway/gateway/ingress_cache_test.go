package gateway

import (
	"testing"
	"time"
)

func TestOwnershipCacheExpiresAndSeparatesOwners(t *testing.T) {
	now := time.Unix(100, 0)
	cache := newOwnershipCache(time.Second)
	cache.put(-100, 7, true, now)

	if owned, ok := cache.get(-100, 7, now.Add(500*time.Millisecond)); !ok || !owned {
		t.Fatal("expected cached owner to be accepted inside TTL")
	}
	if owned, ok := cache.get(-100, 8, now.Add(500*time.Millisecond)); !ok || owned {
		t.Fatal("expected a different bot to be rejected by cached ownership")
	}
	if _, ok := cache.get(-100, 7, now.Add(2*time.Second)); ok {
		t.Fatal("expired ownership must force a Redis recheck")
	}
}
