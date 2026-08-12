package scheduler

import (
	"math/rand"
	"time"
)

// backoffDuration implements plan 018 §Phase C.1's retry contract:
// next_run_at = now + min(base·2^attempts, cap) ± jitter. attempts is the
// task's current (already-incremented, so always >= 1 by the time a
// handler can fail) attempt count — the first retry waits ~base, doubling
// each attempt after that up to cap. Jitter is +/-20% of the un-jittered
// delay, so a batch of tasks that all failed in the same poll tick don't
// all retry at the exact same instant (thundering herd against Postgres).
func backoffDuration(attempts int, base, cap time.Duration) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := base
	for i := 1; i < attempts; i++ {
		if d >= cap {
			d = cap
			break
		}
		d *= 2
	}
	if d > cap {
		d = cap
	}

	jitterRange := int64(d) / 5 // 20%
	if jitterRange <= 0 {
		return d
	}
	jitter := rand.Int63n(2*jitterRange+1) - jitterRange // in [-jitterRange, +jitterRange]
	d += time.Duration(jitter)
	if d < 0 {
		d = 0
	}
	return d
}
