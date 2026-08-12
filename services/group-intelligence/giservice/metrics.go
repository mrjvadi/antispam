package giservice

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// eventsObserved is labeled by observeEventScript's own bounded status
	// enum (accepted/duplicate/capped — never a group_id or user_id, per
	// prog.md §51's unbounded-cardinality rule already applied fleet-wide,
	// e.g. sybil-detection's own metrics.go).
	eventsObserved = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "groupintel_events_observed_total",
		Help: "MessageObservedEvent deliveries processed by group-intelligence, by GIObserveEvent status",
	}, []string{"status"})

	eventsFailed = promauto.NewCounter(prometheus.CounterOpts{
		Name: "groupintel_events_failed_total",
		Help: "MessageObservedEvent deliveries where GIObserveEvent itself returned an error (logged and skipped, never fatal — §8.4)",
	})

	eventsSkippedNoKey = promauto.NewCounter(prometheus.CounterOpts{
		Name: "groupintel_events_skipped_no_hmac_key_total",
		Help: "Events skipped because the HMAC key was unexpectedly absent at handling time (defensive only — LoadConfig already fails fast on a missing key at startup)",
	})

	eventsUnmarshalFailed = promauto.NewCounter(prometheus.CounterOpts{
		Name: "groupintel_events_unmarshal_failed_total",
		Help: "MessageObservedEvent deliveries that failed JSON unmarshal (Term'd, not retried)",
	})
)
