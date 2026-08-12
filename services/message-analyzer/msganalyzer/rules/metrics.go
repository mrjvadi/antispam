package rules

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// outcome cardinality is bounded (4 values) and rule names are a small,
// compile-time-registered set (prog.md §51's cardinality caution), so
// {rule, outcome} together stay safe as label dimensions.
var (
	ruleEvaluations = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "msganalyzer_rule_evaluations_total",
		Help: "Rule evaluations by rule name and outcome (matched, clean, error, skipped)",
	}, []string{"rule", "outcome"})

	ruleDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "msganalyzer_rule_duration_seconds",
		Help:    "Rule evaluation latency",
		Buckets: prometheus.DefBuckets,
	}, []string{"rule"})
)

func observeRule(name string, start time.Time, outcome string) {
	ruleDuration.WithLabelValues(name).Observe(time.Since(start).Seconds())
	ruleEvaluations.WithLabelValues(name, outcome).Inc()
}
