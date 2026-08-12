package giservice

import "time"

// windowBucket derives redisstore.GIObserveEventInput.WindowBucket from an
// event's OccurredAt: a fixed-size UTC time bucket, e.g. "2026-08-08T14-10"
// for a 10-minute size — v1's own chosen scheme, not the master plan's
// (§7.3's stratified-reservoir/hysteresis language belongs to a much later
// piece — the AI-trigger-decision consumer, §7.4 — that doesn't exist yet).
// Why fixed-size, UTC-truncated buckets:
//
//   - Simple and stateless: no external counter, no coordination between
//     concurrent consumer instances — any instance computes the exact same
//     bucket string for the exact same OccurredAt, which is required for
//     observeEventScript's per-window aggregation to mean anything under
//     concurrent delivery.
//   - UTC avoids any DST/timezone ambiguity — matches every other
//     timestamp this project stores (shared/groupintel.ExtractHourOfWeek's
//     own doc comment makes the identical choice for the same reason).
//   - Size is a config knob (GROUPINTEL_WINDOW_BUCKET_SIZE, default 10m)
//     rather than a hardcoded constant, so a future tuning pass doesn't
//     need a code change — but the *scheme* itself (fixed-size, not
//     sliding/adaptive) is deliberately the simplest option that still
//     lets GIObserveResult's MessageCount/ContributorCount mean "this
//     window's count," matching plan 011's own "a reasonable v1 choice…
//     keep it simple" framing for this exact decision.
func windowBucket(t time.Time, size time.Duration) string {
	if size <= 0 {
		size = 10 * time.Minute
	}
	return t.UTC().Truncate(size).Format("2006-01-02T15-04")
}
