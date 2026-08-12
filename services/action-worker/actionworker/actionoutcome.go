package actionworker

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// outcomeFromTelegramResult maps finish's own telegramResult argument
// ("ok"/"already_applied", its only two caller-passed values) onto §6.3's
// outcome vocabulary.
func outcomeFromTelegramResult(telegramResult string) string {
	if telegramResult == "already_applied" {
		return "already_applied"
	}
	return "succeeded"
}

// publishActionOutcome implements Plan 011 §6.3: called from finish()
// (before Ack) for succeeded/already_applied, and from the ErrClassPermanent
// branch (before Term) for failed — the two genuinely terminal dispositions
// this worker reaches; a retryable/rate-limited Nak is not terminal (the
// action may still succeed on redelivery), so it deliberately publishes
// nothing, matching §6.3's own accuracy note that "uncertain" outcomes must
// not be reported as final. Best-effort: publish failure here is logged and
// swallowed, never blocks the Ack/Term it's paired with — this event is
// analytics, not the action's own completion signal.
//
// Source is derived from RuleName's presence (empty = "a direct admin
// command" per ActionRequest.RuleName's own doc comment) — the only origin
// signal ActionRequest carries today; there is no way yet to distinguish a
// genuinely automated "system" action (e.g. a scheduled post) from a direct
// admin command with this field alone. Documented simplification, not
// silently assumed accurate.
// sentMessageID is plan 015 §8 item 4's MessageRef payload, reduced to its
// one genuinely new piece of information — which specific message was
// sent — since GroupID/Source/OccurredAt are already carried by this event
// and duplicating SenderBotID/ChatID here would be redundant with them.
// Zero for every action type except ActionSendMessage/ActionSendPhoto,
// omitted from the wire event in that case.
func (w *Worker) publishActionOutcome(ctx context.Context, req models.ActionRequest, outcome, telegramClass string, sentMessageID int64) {
	if w.pub == nil {
		return
	}
	event := models.ActionOutcomeEvent{
		Envelope:      models.NewEventEnvelope("action-worker", 0, 0),
		ActionID:      idempotencyKeyFor(req),
		GroupID:       req.GroupID,
		Action:        req.Action,
		Outcome:       outcome,
		Source:        sourceForAction(req),
		AffectedCount: affectedCountFor(req),
		TelegramClass: telegramClass,
		SentMessageID: sentMessageID,
		OccurredAt:    time.Now(),
	}
	subject := models.SubjectActionExecuted
	if outcome == "failed" {
		subject = models.SubjectActionFailed
	}
	if err := w.pub.Publish(ctx, subject, event); err != nil {
		// Warn, not Debug: "non-critical" means this never blocks the
		// moderation/action path that already succeeded — it does NOT mean
		// the failure should be invisible. A Debug-only line here was
		// silent in a normal run (this project's default LOG_LEVEL is
		// Info), which would hide a systemic NATS/publisher problem
		// entirely from an operator.
		w.log.Warn("action outcome publish failed — dropping, non-critical",
			logger.Error(err), logger.String("action", string(req.Action)), logger.String("outcome", outcome))
	}
}

// sourceForAction derives ActionOutcomeEvent.Source from RuleName's
// presence — see publishActionOutcome's own doc comment for why this is a
// documented simplification, not a fully accurate signal.
func sourceForAction(req models.ActionRequest) string {
	if req.RuleName != "" {
		return "rule"
	}
	return "admin_command"
}

// affectedCountFor derives ActionOutcomeEvent.AffectedCount: the full
// MessageIDs list for ActionPurge, else 1 (every other action targets
// exactly one message/user).
func affectedCountFor(req models.ActionRequest) int {
	if len(req.MessageIDs) > 0 {
		return len(req.MessageIDs)
	}
	return 1
}
