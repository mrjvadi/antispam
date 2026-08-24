package msganalyzer

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// shadowFingerprintComparisons backs plan 009 Phase B's shadow-comparison
// requirement — "shadow comparison بین old/new fingerprints metric شود".
// outcome is "match" or "mismatch" only (bounded cardinality, no group/user
// label — prog.md §51's cardinality caution) so this never becomes a
// per-message, unbounded-label metric; it only answers "how often would
// switching to the new normalizer change the fingerprint", nothing about
// which specific message.
var shadowFingerprintComparisons = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "msganalyzer_shadow_fingerprint_comparisons_total",
	Help: "Plan 009 Phase B shadow comparison: legacy vs normalizer.TextViews fingerprint agreement",
}, []string{"outcome"})

func observeShadowFingerprint(matched bool) {
	if matched {
		shadowFingerprintComparisons.WithLabelValues("match").Inc()
		return
	}
	shadowFingerprintComparisons.WithLabelValues("mismatch").Inc()
}

// handleDuration is labeled by kind ("text"/"media") — mirrors handle()'s
// own two entry points (handle/handleMedia). Wall-clock, start to finish,
// including every Rule/DB/Redis/Mongo call the message makes — the
// per-rule ruleDuration histogram (rules/metrics.go) only covers time
// *inside* the Rule Engine, not exemption/filter checks or archiving
// around it.
var handleDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
	Name:    "msganalyzer_handle_duration_seconds",
	Help:    "Wall-clock time to fully process one NATS message, start to finish",
	Buckets: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1},
}, []string{"kind"})
