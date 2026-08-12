package scheduler

// Priority orders task claims (plan 018 §Phase C.2: "ORDER BY priority,
// run_at", claim critical before normal before low). Lower value claims
// first — intentionally mirroring Plan 010's Priority Action Queue tiers
// (prog.md §19: critical/normal/low), so the two systems reason about
// urgency the same way even though the scheduler is its own package with
// its own numeric encoding (a string column can't sort "critical" before
// "normal" before "low" alphabetically, which is why Plan 010's queue uses
// separate NATS subjects instead of a sortable column).
type Priority int16

const (
	PriorityCritical Priority = 0
	PriorityNormal   Priority = 1
	PriorityLow      Priority = 2
)

// scheduleOptions collects Schedule's optional parameters. Not exported —
// callers only ever see the ScheduleOption functions below.
type scheduleOptions struct {
	priority Priority
	dedupKey *string
}

type ScheduleOption func(*scheduleOptions)

// WithPriority sets the task's claim priority. Every existing Schedule call
// site omits this and gets PriorityNormal, unchanged from today's behavior.
func WithPriority(p Priority) ScheduleOption {
	return func(o *scheduleOptions) { o.priority = p }
}

// WithDedupKey prevents a second task from being created while one with the
// same key is still pending — a caller that gets retried (e.g. a NATS
// redelivery) doesn't durably double-schedule the same operation. Omit this
// (the default for every existing caller) to keep today's behavior: every
// Schedule call creates a new row, no dedup.
func WithDedupKey(key string) ScheduleOption {
	return func(o *scheduleOptions) { o.dedupKey = &key }
}
