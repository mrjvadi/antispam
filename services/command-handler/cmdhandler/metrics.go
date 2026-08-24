package cmdhandler

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// commandsProcessed labels by canonical command id (shared/commands — a
// small compile-time-registered set, safe cardinality) and outcome
// (allowed, denied, error).
var commandsProcessed = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "cmdhandler_commands_processed_total",
	Help: "Commands processed by command id and permission-check outcome",
}, []string{"command", "outcome"})

// handleDuration: wall-clock time to fully process one command, start to
// finish — see dispatcher/metrics.go's routeDuration doc comment for why
// this was added fleet-wide (2026-08-17 load-test pprof pass).
var handleDuration = promauto.NewHistogram(prometheus.HistogramOpts{
	Name:    "cmdhandler_handle_duration_seconds",
	Help:    "Wall-clock time to fully process one NATS command message, start to finish",
	Buckets: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1},
})
