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
)
