package rulesnapshot

import (
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/ruledsl"
)

// Preview is plan 009 §23 Phase F item 5's "/testrule must be side-effect
// free" made real: compiles candidate alongside existing (so the preview
// reflects how candidate would actually behave once promoted, evaluated
// together with whatever's already active — not in isolation) and reports
// whether candidate specifically matched ctx. Pure — no Mongo/Redis
// access, no message sent, nothing written; safe to call as many times as
// an admin wants while drafting a rule.
//
// compileErr is non-nil only when candidate itself fails to compile — an
// existing rule failing to compile is not this function's concern (that's
// RefreshSnapshot's job, already handled with its own isolation), so it's
// silently excluded from the evaluated set rather than surfaced here,
// exactly like RefreshSnapshot already treats a broken existing rule.
func Preview(candidate ruledsl.Doc, existing []ruledsl.Doc, ctx ruledsl.PipelineContext, limits ruledsl.Limits) (matched bool, finding *models.Finding, compileErr error) {
	docs := make([]ruledsl.Doc, 0, len(existing)+1)
	docs = append(docs, existing...)
	docs = append(docs, candidate)

	rs, failures := ruledsl.Compile(docs, limits)
	for _, f := range failures {
		if f.RuleID == candidate.ID {
			return false, nil, f
		}
	}

	for _, f := range rs.Evaluate(ctx) {
		if f.RuleID == candidate.ID {
			fCopy := f
			return true, &fCopy, nil
		}
	}
	return false, nil, nil
}
