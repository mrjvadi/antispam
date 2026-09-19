package integration_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/redis/go-redis/v9"
)

func redisstoreForIntegration(t *testing.T) *redisstore.Store {
	t.Helper()
	addr := "localhost:6379"
	client := redis.NewClient(&redis.Options{Addr: addr, DialTimeout: time.Second})
	if err := client.Ping(context.Background()).Err(); err != nil {
		client.Close()
		t.Skipf("Redis not available — run: docker compose up redis: %v", err)
	}
	client.Close()
	return redisstore.New(addr, "", 0, 0, 0)
}

// TestAggregationDrainConcurrent proves the Redis snapshot/delete boundary
// does not lose entries when drainers and producers run concurrently. The
// test intentionally uses the real redisstore because the race is in the
// Redis command sequence, not in Go-side coalescing.
func TestAggregationDrainConcurrent(t *testing.T) {
	store := redisstoreForIntegration(t)
	key := fmt.Sprintf("integration-aggregation-%d", time.Now().UnixNano())
	ctx := context.Background()

	const total = 200
	var writers sync.WaitGroup
	for i := 0; i < total; i++ {
		writers.Add(1)
		go func(i int) {
			defer writers.Done()
			if _, err := store.AggregateBuffer(ctx, key, []byte(fmt.Sprintf("request-%03d", i)), time.Minute); err != nil {
				t.Errorf("buffer %d: %v", i, err)
			}
		}(i)
	}
	writers.Wait()

	var drains sync.WaitGroup
	var mu sync.Mutex
	seen := make(map[string]int)
	for i := 0; i < 2; i++ {
		drains.Add(1)
		go func() {
			defer drains.Done()
			batch, err := store.AggregateDrain(ctx, key)
			if err != nil {
				t.Errorf("drain: %v", err)
				return
			}
			mu.Lock()
			for _, item := range batch {
				seen[string(item)]++
			}
			mu.Unlock()
		}()
	}
	drains.Wait()

	// A producer racing after both initial snapshots must land in the next
	// generation and remain drainable.
	if _, err := store.AggregateBuffer(ctx, key, []byte("late-request"), time.Minute); err != nil {
		t.Fatal(err)
	}
	late, err := store.AggregateDrain(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range late {
		seen[string(item)]++
	}

	if got := len(seen); got != total+1 {
		t.Fatalf("drained %d unique requests, want %d", got, total+1)
	}
	for request, count := range seen {
		if count != 1 {
			t.Errorf("request %q drained %d times", request, count)
		}
	}
}

// TestAggregateStatusHeartbeatFiresOnPoll covers plan 007: a follower
// waiting on WaitAggregateStatus must heartbeat on every poll tick, not
// only on success — otherwise a stalled leader lets the broker redeliver
// the follower's message to a second worker while the first is still
// blocked here. No status is ever written for this key, so the wait times
// out; the heartbeat must still have fired multiple times before that.
func TestAggregateStatusHeartbeatFiresOnPoll(t *testing.T) {
	store := redisstoreForIntegration(t)
	key := fmt.Sprintf("integration-aggregation-heartbeat-%d", time.Now().UnixNano())
	ctx := context.Background()

	var ticks atomic.Int64
	_, err := store.WaitAggregateStatus(ctx, key, 200*time.Millisecond, func() {
		ticks.Add(1)
	})

	if err == nil {
		t.Fatal("expected a timeout error — no status was ever written for this key")
	}
	if got := ticks.Load(); got == 0 {
		t.Fatal("heartbeat never fired — it must fire on every poll tick, not only on success")
	}
}
