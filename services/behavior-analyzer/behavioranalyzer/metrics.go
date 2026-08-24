package behavioranalyzer

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// handleDuration: see dispatcher/metrics.go's routeDuration doc comment
// for why this was added fleet-wide (2026-08-17 load-test pprof pass).
// message_seen deliveries are buffered (bufferSeen), not written
// synchronously — this histogram covers only the (fast, non-DB) handle()
// dispatch itself; flushSeenDuration below covers the actual batch write.
var handleDuration = promauto.NewHistogram(prometheus.HistogramOpts{
	Name:    "behavioranalyzer_handle_duration_seconds",
	Help:    "Wall-clock time to fully process one NATS message, start to finish",
	Buckets: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1},
})

var flushSeenDuration = promauto.NewHistogram(prometheus.HistogramOpts{
	Name:    "behavioranalyzer_flush_seen_duration_seconds",
	Help:    "Wall-clock time of one flushSeen batch write to Postgres",
	Buckets: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1},
})
