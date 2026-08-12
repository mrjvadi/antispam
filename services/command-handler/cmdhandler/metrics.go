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
