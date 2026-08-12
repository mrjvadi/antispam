package adaptivepool

import (
	"context"
	"errors"
	"sync"
)

// ErrLimiterClosed is returned by Acquire once Close has been called —
// every blocked and future waiter gets this, never a silent hang.
var ErrLimiterClosed = errors.New("adaptivepool: limiter closed")

// Limiter is a cancellable, dynamically resizable admission gate — plan
// 010 §5.2's own invariants, implemented exactly as that section
// prescribes: a mutex-protected state plus a replaceable notification
// channel (never a buffered channel resized as a semaphore — the plan
// explicitly calls that out as race/deadlock/permit-leak prone), so a
// waiter can select between ctx.Done() and a limit/release notification
// without a per-waiter helper goroutine.
type Limiter struct {
	mu       sync.Mutex
	min      int
	max      int
	limit    int
	inFlight int
	closed   bool
	notify   chan struct{} // closed and replaced on every state change a waiter might care about
}

// NewLimiter creates a Limiter starting at initial permits, adjustable
// later via SetLimit within [min, max]. Panics on an invalid
// min/initial/max relationship — this is a programming error, not a
// runtime condition a caller should need to handle (the same class of
// mistake Policy.Validate exists to catch before a Limiter is ever
// constructed from one).
func NewLimiter(min, initial, max int) *Limiter {
	if min <= 0 || max < min || initial < min || initial > max {
		panic("adaptivepool: invalid NewLimiter(min, initial, max)")
	}
	return &Limiter{
		min:    min,
		max:    max,
		limit:  initial,
		notify: make(chan struct{}),
	}
}

// Acquire blocks until a permit is available, ctx is done, or the Limiter
// is closed — whichever comes first. It never spawns a goroutine.
func (l *Limiter) Acquire(ctx context.Context) error {
	for {
		l.mu.Lock()
		if l.closed {
			l.mu.Unlock()
			return ErrLimiterClosed
		}
		if l.inFlight < l.limit {
			l.inFlight++
			l.mu.Unlock()
			return nil
		}
		ch := l.notify
		l.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
			// State changed (a Release, a SetLimit increase, or Close) —
			// loop and re-check under the lock rather than assuming a
			// permit is actually available (another waiter may have taken
			// it first).
		}
	}
}

// Release returns exactly one permit and wakes any waiters. Calling
// Release without a matching successful Acquire is a caller bug (it would
// under-count InFlight); Release does not itself defend against that, the
// same way sync.Mutex.Unlock doesn't defend against an unmatched call.
func (l *Limiter) Release() {
	l.mu.Lock()
	if l.inFlight > 0 {
		l.inFlight--
	}
	l.wakeLocked()
	l.mu.Unlock()
}

// SetLimit changes the enforced limit, clamped to [min, max]. A decrease
// below the current InFlight count does not forcibly evict already-
// admitted work — per plan 010 §5.2, InFlight may temporarily exceed Limit
// after a decrease, until enough in-flight work finishes on its own for
// InFlight to fall back under the new, lower Limit; only new Acquire calls
// are gated by the updated value.
func (l *Limiter) SetLimit(n int) {
	l.mu.Lock()
	if n < l.min {
		n = l.min
	}
	if n > l.max {
		n = l.max
	}
	l.limit = n
	l.wakeLocked()
	l.mu.Unlock()
}

// Close releases every current and future waiter with ErrLimiterClosed.
// Idempotent — safe to call more than once.
func (l *Limiter) Close() {
	l.mu.Lock()
	if !l.closed {
		l.closed = true
		l.wakeLocked()
	}
	l.mu.Unlock()
}

// Snapshot returns the Limiter's current state for metrics/debugging.
func (l *Limiter) Snapshot() Snapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Snapshot{Limit: l.limit, InFlight: l.inFlight}
}

// wakeLocked closes the current notify channel (waking every waiter
// blocked on it) and installs a fresh one. Must be called with mu held.
func (l *Limiter) wakeLocked() {
	close(l.notify)
	l.notify = make(chan struct{})
}
