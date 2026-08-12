package eventsmanager

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// emitBehaviorSignal (plan 008 §7.3) is best-effort — a lost signal only
// degrades behavior aggregation accuracy, never the join-gate/moderation
// decision it's reporting on, so failures are logged and dropped, never
// retried against the source event.
func (m *Manager) emitBehaviorSignal(ctx context.Context, userID, groupID int64, signalType string) {
	sig := models.BehaviorSignalEvent{
		Envelope:   models.NewEventEnvelope("events-manager", 0, 0),
		UserID:     userID,
		GroupID:    groupID,
		Timestamp:  time.Now(),
		SignalType: signalType,
	}
	if err := m.pub.Publish(ctx, models.SubjectBehaviorSignal, sig); err != nil {
		// Warn, not Debug — see action-worker's identical rationale:
		// "non-critical" means non-blocking, not invisible.
		m.log.Warn("behavior signal publish failed — dropping, non-critical", logger.Error(err), logger.String("signal", signalType))
	}
}
