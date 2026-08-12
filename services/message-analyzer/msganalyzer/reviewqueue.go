package msganalyzer

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// PartitionByConfidence splits a message's violations into auto (drives a
// real ActionRequest via models.BuildActionsFromViolations, same as every
// rule before phase 3K) and review (held in the Review Queue instead —
// prog.md §45's "medium confidence"). A violation with Confidence == nil
// is unscored and always counts as auto, so no rule written before this
// field existed changes behavior. Exported (a pure, stateless function —
// no reason not to) for unit tests and any future caller, e.g. Phase 4's
// Moderation Intelligence Engine.
func PartitionByConfidence(violations []models.Violation, threshold float64) (auto, review []models.Violation) {
	for _, v := range violations {
		if v.Confidence != nil && *v.Confidence < threshold {
			review = append(review, v)
			continue
		}
		auto = append(auto, v)
	}
	return auto, review
}

// enqueueReview writes one Review Queue row per held violation — best
// effort, same as every other Postgres/Mongo write in this pipeline; a
// failure here must never block message processing.
func (a *Analyzer) enqueueReview(ctx context.Context, event models.TextEvent, violations []models.Violation) {
	if a.pg == nil {
		return
	}
	for _, v := range violations {
		if _, err := a.pg.AddReviewQueueEntry(ctx, pgstore.ReviewQueueEntry{
			GroupID:       event.ChatID,
			UserID:        event.UserID,
			MessageID:     event.MessageID,
			ViolationType: string(v.Type),
			RuleName:      v.Rule,
			RuleVersion:   v.RuleVersion,
			Detail:        v.Detail,
			Severity:      v.Severity,
			Confidence:    v.Confidence,
		}); err != nil {
			a.log.Warn("review queue: failed to enqueue", logger.Error(err))
		}
	}
}
