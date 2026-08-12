package rules

import (
	"context"
	"sort"
	"time"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// RunResult is the Registry's output: every violation found, plus the names
// of rules skipped by a short-circuit — kept for audit/explainability
// (prog.md §16 explicitly requires evidence/metrics to survive a skip, not
// be silently dropped).
type RunResult struct {
	Violations []models.Violation
	Skipped    []string
}

// Registry runs a fixed, compile-time-registered set of Rules in priority
// order (prog.md §15 — no dynamic .so plugins). Adding a new moderation
// feature means implementing and registering one more Rule, never touching
// this file.
type Registry struct {
	rules []Rule
}

// NewRegistry sorts rules by Priority ascending once at construction —
// Run never needs to re-sort per message.
func NewRegistry(rs ...Rule) *Registry {
	sorted := make([]Rule, len(rs))
	copy(sorted, rs)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Priority() < sorted[j].Priority() })
	return &Registry{rules: sorted}
}

// Run evaluates every applicable rule against pctx, short-circuiting once a
// rule reports a Definitive result. A rule that errors is skipped for this
// message only (prog.md §15's "safe failure isolation") — one buggy or
// timing-out rule must never take down the rest of the pipeline.
func (r *Registry) Run(ctx context.Context, pctx *PipelineContext) RunResult {
	var out RunResult
	definitive := false

	for _, rule := range r.rules {
		if definitive {
			out.Skipped = append(out.Skipped, rule.Name())
			ruleEvaluations.WithLabelValues(rule.Name(), "skipped").Inc()
			continue
		}
		if !rule.Applies(pctx) {
			continue
		}
		start := time.Now()
		res, err := rule.Evaluate(ctx, pctx)
		if err != nil {
			observeRule(rule.Name(), start, "error")
			continue
		}
		if len(res.Violations) > 0 {
			observeRule(rule.Name(), start, "matched")
		} else {
			observeRule(rule.Name(), start, "clean")
		}
		// Stamp provenance (prog.md §23) here, once, rather than repeating
		// r.Name()/r.Version() in every violation literal each Rule returns.
		for i := range res.Violations {
			res.Violations[i].Rule = rule.Name()
			res.Violations[i].RuleVersion = rule.Version()
		}
		out.Violations = append(out.Violations, res.Violations...)
		if res.Definitive {
			definitive = true
		}
	}
	return out
}
