package actionworker

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// emitBehaviorSignal (plan 008 §7.3) fires only for the action types that
// map onto a defined behavior signal — most executed actions (sends,
// edits, pins, promotions) have no behavior-tracking meaning and are
// deliberately silent here. Best-effort: a lost signal only degrades
// aggregation accuracy, never moderation correctness, so this never Naks.
func (w *Worker) emitBehaviorSignal(ctx context.Context, req models.ActionRequest) {
	var signalType string
	switch req.Action {
	case models.ActionWarn:
		signalType = models.SignalWarnReceived
	case models.ActionBan, models.ActionGlobalBan:
		signalType = models.SignalBanReceived
	default:
		return
	}
	w.emitBehaviorSignalDirect(ctx, req.UserID, req.GroupID, signalType)
}

// emitBehaviorSignalDirect is the primitive emitBehaviorSignal wraps —
// used directly by callers (e.g. handleCaptchaTimeoutTask) whose signal
// type isn't derivable from an ActionRequest's Action field. Best-effort:
// a lost signal only degrades behavior aggregation accuracy, never the
// action that already executed, so failures are logged and dropped.
func (w *Worker) emitBehaviorSignalDirect(ctx context.Context, userID, groupID int64, signalType string) {
	if w.pub == nil {
		return
	}
	sig := models.BehaviorSignalEvent{
		Envelope:   models.NewEventEnvelope("action-worker", 0, 0),
		UserID:     userID,
		GroupID:    groupID,
		Timestamp:  time.Now(),
		SignalType: signalType,
	}
	if err := w.pub.Publish(ctx, models.SubjectBehaviorSignal, sig); err != nil {
		// Warn, not Debug — see publishActionOutcome's identical rationale
		// in actionoutcome.go: "non-critical" means non-blocking, not
		// invisible.
		w.log.Warn("behavior signal publish failed — dropping, non-critical", logger.Error(err), logger.String("signal", signalType))
	}
}

// reportFlood records a temporary FloodWait on a bot so the Bot Registry's
// health-based selection deprioritizes it until the wait passes.
func (w *Worker) reportFlood(ctx context.Context, botID int64, retryAfter int) {
	if w.registry == nil {
		return
	}
	if err := w.registry.ReportHealth(ctx, redisstore.BotHealth{
		BotID:      botID,
		FloodUntil: time.Now().Add(time.Duration(retryAfter+5) * time.Second),
	}); err != nil {
		w.log.Warn("report flood health failed", logger.Error(err), logger.Int64("bot_id", botID))
	}
}
