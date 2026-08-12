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
