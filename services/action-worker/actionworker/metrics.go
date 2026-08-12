package actionworker

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	actionsExecuted = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "action_worker_executed_total",
		Help: "Actions sent to Telegram API",
	}, []string{"action", "status"})

	apiLatency = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "action_worker_api_latency_seconds",
		Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2, 5},
	}, []string{"method"})

	// rateLimitHits is a plain Counter, not a CounterVec (plan 010 §14
	// Phase 1 item 4) — it used to carry a group_id label, one time series
	// per group the bot has ever served, an unbounded-cardinality label
	// that directly violates prog.md §51's own metric discipline. The
	// per-group detail this label existed for is already available from
	// the "Telegram 429 — pausing group" log line right next to the
	// increment call site, which is the correct place for a per-group
	// value, not a metric label.
	rateLimitHits = promauto.NewCounter(prometheus.CounterOpts{
		Name: "action_worker_rate_limit_total",
		Help: "429 responses from Telegram, across all groups",
	})

	pendingActions = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "action_worker_pending_total",
		Help: "Currently in-flight action calls",
	})

	// messageCleanupJobs* back plan 015 Phase E's shadow cleanup planner
	// (child plan 070) — projected planned/due/overdue message_cleanup_jobs
	// counts, refreshed periodically by messagecleanupmetrics.go. Gauges,
	// not counters: each tick reports the current state of the table, not
	// an accumulating total.
	messageCleanupJobsPlanned = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "action_worker_message_cleanup_jobs_planned",
		Help: "Pending message_cleanup_jobs not yet due (shadow planner, plan 015 Phase E — no consumer executes these yet)",
	})
	messageCleanupJobsDue = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "action_worker_message_cleanup_jobs_due",
		Help: "Pending message_cleanup_jobs past due_at but not yet past deadline_at (shadow planner, plan 015 Phase E — no consumer executes these yet)",
	})
	messageCleanupJobsOverdue = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "action_worker_message_cleanup_jobs_overdue",
		Help: "Pending message_cleanup_jobs past deadline_at, i.e. would already be 'expired' if a consumer existed (shadow planner, plan 015 Phase E)",
	})
)
