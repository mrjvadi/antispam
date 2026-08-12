package adaptivepool

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestLimiter_AcquireUpToLimitThenBlocks(t *testing.T) {
	l := NewLimiter(1, 2, 5)

	if err := l.Acquire(context.Background()); err != nil {
		t.Fatalf("acquire 1: %v", err)
	}
	if err := l.Acquire(context.Background()); err != nil {
		t.Fatalf("acquire 2: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := l.Acquire(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("acquire 3 (at limit): got %v, want context.DeadlineExceeded", err)
	}
}

func TestLimiter_ReleaseWakesAWaiter(t *testing.T) {
	l := NewLimiter(1, 1, 5)
	if err := l.Acquire(context.Background()); err != nil {
		t.Fatalf("initial acquire: %v", err)
	}

	acquired := make(chan error, 1)
	go func() {
		acquired <- l.Acquire(context.Background())
	}()

	time.Sleep(20 * time.Millisecond) // let the goroutine block on Acquire
	l.Release()

	select {
	case err := <-acquired:
		if err != nil {
			t.Fatalf("waiter's Acquire failed after Release: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Release did not wake the blocked waiter within 1s")
	}
}

func TestLimiter_AcquireIsCancellable(t *testing.T) {
	l := NewLimiter(1, 1, 5)
	if err := l.Acquire(context.Background()); err != nil {
		t.Fatalf("initial acquire: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- l.Acquire(ctx) }()

	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel did not unblock Acquire within 1s")
	}
}

func TestLimiter_SetLimitIncreaseWakesWaiters(t *testing.T) {
	l := NewLimiter(1, 1, 5)
	if err := l.Acquire(context.Background()); err != nil {
		t.Fatalf("initial acquire: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- l.Acquire(context.Background()) }()
	time.Sleep(20 * time.Millisecond)

	l.SetLimit(2) // raises the limit without any Release

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("waiter's Acquire failed after SetLimit increase: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("SetLimit increase did not wake the blocked waiter within 1s")
	}
}

func TestLimiter_SetLimitClampsToMinMax(t *testing.T) {
	l := NewLimiter(2, 5, 10)
	l.SetLimit(100)
	if got := l.Snapshot().Limit; got != 10 {
		t.Errorf("SetLimit(100) with Max=10: got limit %d, want 10", got)
	}
	l.SetLimit(-5)
	if got := l.Snapshot().Limit; got != 2 {
		t.Errorf("SetLimit(-5) with Min=2: got limit %d, want 2", got)
	}
}

func TestLimiter_DecreaseDoesNotEvictInFlightWork(t *testing.T) {
	l := NewLimiter(1, 5, 5)
	for i := 0; i < 5; i++ {
		if err := l.Acquire(context.Background()); err != nil {
			t.Fatalf("acquire %d: %v", i, err)
		}
	}

	l.SetLimit(1) // decrease well below the current InFlight of 5

	snap := l.Snapshot()
	if snap.InFlight != 5 {
		t.Fatalf("InFlight = %d, want 5 (decrease must not forcibly evict already-admitted work)", snap.InFlight)
	}
	if snap.Limit != 1 {
		t.Fatalf("Limit = %d, want 1", snap.Limit)
	}

	// A new Acquire must still be gated by the new, lower limit.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := l.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("new Acquire after over-limit InFlight: got %v, want context.DeadlineExceeded", err)
	}
}

func TestLimiter_CloseReleasesAllWaiters(t *testing.T) {
	l := NewLimiter(1, 1, 1)
	if err := l.Acquire(context.Background()); err != nil {
		t.Fatalf("initial acquire: %v", err)
	}

	const waiters = 5
	results := make(chan error, waiters)
	for i := 0; i < waiters; i++ {
		go func() { results <- l.Acquire(context.Background()) }()
	}
	time.Sleep(20 * time.Millisecond)

	l.Close()

	for i := 0; i < waiters; i++ {
		select {
		case err := <-results:
			if !errors.Is(err, ErrLimiterClosed) {
				t.Errorf("waiter %d: got %v, want ErrLimiterClosed", i, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("waiter %d was not released by Close within 1s", i)
		}
	}
}

func TestLimiter_CloseIsIdempotent(t *testing.T) {
	l := NewLimiter(1, 1, 1)
	l.Close()
	l.Close() // must not panic (double-close of the notify channel)

	if err := l.Acquire(context.Background()); !errors.Is(err, ErrLimiterClosed) {
		t.Fatalf("Acquire after double-Close: got %v, want ErrLimiterClosed", err)
	}
}

func TestLimiter_NewLimiterPanicsOnInvalidBounds(t *testing.T) {
	cases := []struct {
		name              string
		min, initial, max int
	}{
		{"min zero", 0, 1, 5},
		{"max below min", 5, 5, 1},
		{"initial below min", 2, 1, 5},
		{"initial above max", 2, 10, 5},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("NewLimiter(%d, %d, %d) should have panicked", tt.min, tt.initial, tt.max)
				}
			}()
			NewLimiter(tt.min, tt.initial, tt.max)
		})
	}
}

// TestLimiter_ConcurrentAcquireReleaseNeverExceedsLimit is a race-detector
// stress test: many goroutines acquiring/releasing concurrently must never
// observe InFlight exceeding the current Limit at admission time (plan 010
// §5.2's core invariant), and the Limiter itself must never deadlock or
// leak a permit.
func TestLimiter_ConcurrentAcquireReleaseNeverExceedsLimit(t *testing.T) {
	l := NewLimiter(1, 3, 3)
	const goroutines = 50
	const iterations = 50

	var wg sync.WaitGroup
	var violations int32
	var mu sync.Mutex

	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				err := l.Acquire(ctx)
				cancel()
				if err != nil {
					continue
				}
				snap := l.Snapshot()
				if snap.InFlight > snap.Limit {
					mu.Lock()
					violations++
					mu.Unlock()
				}
				l.Release()
			}
		}()
	}
	wg.Wait()

	if violations > 0 {
		t.Errorf("observed InFlight > Limit %d times across %d acquire/release cycles", violations, goroutines*iterations)
	}
	if got := l.Snapshot().InFlight; got != 0 {
		t.Errorf("InFlight = %d after all goroutines finished, want 0 (permit leak)", got)
	}
}
