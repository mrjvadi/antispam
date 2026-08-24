package dispatcher

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	updatesRouted = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "dispatcher_updates_routed_total",
		Help: "Telegram updates routed by type",
	}, []string{"type"})

	duplicateUpdatesDropped = promauto.NewCounter(prometheus.CounterOpts{
		Name: "dispatcher_duplicate_updates_dropped_total",
		Help: "Raw updates dropped by the (bot_label, update_id) ingestion-level dedup",
	})

	// commandsRouted labels by canonical commands.ID (shared/commands), a
	// small compile-time-registered set — safe cardinality.
	commandsRouted = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "dispatcher_commands_routed_total",
		Help: "Commands routed by canonical command id",
	}, []string{"command"})

	// routeDuration answers "which stage of the pipeline is slow" (found
	// 2026-08-17 via a load-test pprof pass: no service besides gateway/
	// action-worker/nsfw had ever measured its own per-message processing
	// time, only counters). Wall-clock time of one route() call, start to
	// finish — includes every DB/Redis/Mongo round trip route makes, not
	// just CPU.
	routeDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "dispatcher_route_duration_seconds",
		Help:    "Wall-clock time to route one NATS update, start to finish",
		Buckets: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1},
	})
)
