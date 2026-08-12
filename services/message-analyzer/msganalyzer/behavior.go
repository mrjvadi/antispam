package msganalyzer

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// emitBehaviorSignal publishes to SubjectBehaviorSignal best-effort (plan
// 008 §7.2's "پیام clean... رکورد durable جدا ساخته نشود" principle means
// this must never be allowed to Nak/retry the source message — a lost
// behavior signal only degrades aggregation accuracy, never moderation
// correctness). Envelope is filled in here so every call site only needs
// to set the fields that actually vary per signal.
func (a *Analyzer) emitBehaviorSignal(ctx context.Context, sig models.BehaviorSignalEvent) {
	if sig.Timestamp.IsZero() {
		sig.Timestamp = time.Now()
	}
	sig.Envelope = models.NewEventEnvelope("message-analyzer", 0, 0)
	if err := a.pub.Publish(ctx, models.SubjectBehaviorSignal, sig); err != nil {
		// Warn, not Debug — see action-worker's identical rationale:
		// "non-critical" means non-blocking, not invisible.
		a.log.Warn("behavior signal publish failed — dropping, non-critical", logger.Error(err), logger.String("signal", sig.SignalType))
	}
}

// behaviorSignalForViolation maps a Rule Engine ViolationType onto plan
// 008 §7.3's sample signal list, falling back to the generic
// SignalRuleViolation for any type without an obvious match — every
// violation still gets recorded, just under a broader bucket instead of a
// guessed-at specific one.
func behaviorSignalForViolation(t models.ViolationType) string {
	switch t {
	case models.ViolationFlood:
		return models.SignalFloodHit
	case models.ViolationDuplicate:
		return models.SignalDuplicateHit
	case models.ViolationCrossGroup:
		return models.SignalCrossGroupCampaign
	case models.ViolationLink:
		return models.SignalLinkSpam
	case models.ViolationNSFW:
		return models.SignalNSFWHit
	default:
		return models.SignalRuleViolation
	}
}
