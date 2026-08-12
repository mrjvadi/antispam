package scheduler

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// tasksRetried counts a failed attempt that still has budget left and
	// was rescheduled with backoff (plan 018 §Phase C.1). task_type is a
	// bounded label — one time series per distinct TaskHandler a service
	// registers (a handful of known constants, e.g. TaskTypeCaptchaTimeout),
	// not a per-task or per-group value, so this stays within prog.md §51's
	// cardinality discipline.
	tasksRetried = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "scheduler_tasks_retried_total",
		Help: "Scheduled tasks that failed and were rescheduled with backoff",
	}, []string{"task_type"})

	// tasksDLQ counts a failed attempt that exhausted its retry budget and
	// moved to the terminal 'dlq' status — previously these died silently
	// as 'failed' with no metric, no alert, no way to notice short of
	// grepping the database.
	tasksDLQ = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "scheduler_tasks_dlq_total",
		Help: "Scheduled tasks that exhausted their retry budget and moved to the dead-letter queue",
	}, []string{"task_type"})

	// tasksSkippedStale counts a SkipIfStale-policy task (plan 018 §Phase
	// C.4) that was claimed too long after it was due and marked done
	// without ever running its handler. task_type is bounded the same way
	// as the two metrics above — only task types a handler explicitly
	// registers a catch-up policy for ever get a series here.
	tasksSkippedStale = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "scheduler_tasks_skipped_stale_total",
		Help: "Scheduled tasks skipped without running because they were claimed past their SkipIfStale catch-up window",
	}, []string{"task_type"})
)
