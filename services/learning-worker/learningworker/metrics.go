package learningworker

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// sweepDuration measures a whole pass over every group. Buckets run much
// longer than the fleet's per-message histograms on purpose: this is a
// periodic batch job over a multi-week window, where seconds-to-minutes
// is normal and only a runaway sweep is interesting.
var sweepDuration = promauto.NewHistogram(prometheus.HistogramOpts{
	Name:    "learningworker_sweep_duration_seconds",
	Help:    "Wall-clock time of one full learning sweep across all groups",
	Buckets: []float64{0.1, 0.5, 1, 5, 15, 30, 60, 300, 900},
})

var groupsAnalyzed = promauto.NewGauge(prometheus.GaugeOpts{
	Name: "learningworker_groups_analyzed",
	Help: "Number of groups examined in the most recent sweep",
})

// recommendationsProduced counts proposals written or refreshed, by kind
// — the signal that tells an operator whether learning is actually
// finding anything, without having to query Postgres.
var recommendationsProduced = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "learningworker_recommendations_total",
	Help: "Learning recommendations written or refreshed, by kind",
}, []string{"kind"})

// universalPatterns counts patterns promoted into the cross-group library
// (prog.md §32.8) — separate from recommendationsProduced because a
// universal pattern is a fleet-wide fact, not one group's proposal.
var universalPatterns = promauto.NewCounter(prometheus.CounterOpts{
	Name: "learningworker_universal_patterns_total",
	Help: "Patterns written to the global pattern library",
})
