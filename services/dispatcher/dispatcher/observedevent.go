package dispatcher

import (
	"context"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// publishMessageObserved implements Plan 011 §6.1: a single, message-kind-
// independent "the bot saw this" signal, fired once per message from
// routeMessage before any type-specific routing/early-return. Best-effort —
// logs and swallows its own error rather than returning one, since this is
// an explicitly Class-C (analytics, not moderation-critical) event per the
// master plan's own §6.1 failure-handling note; a publish failure here must
// never block or Nak the moderation path routeMessage continues into right
// after this call.
func (d *Dispatcher) publishMessageObserved(ctx context.Context, updateID int64, m *rawMessage, observationKind string) {
	err := d.pub.Publish(ctx, models.SubjectMessageObserved, models.MessageObservedEvent{
		Envelope:        models.NewEventEnvelope("dispatcher", updateID, 0),
		UpdateID:        updateID,
		GroupID:         m.Chat.ID,
		MessageID:       m.MessageID,
		UserID:          m.From.ID,
		OccurredAt:      time.Unix(m.Date, 0),
		ObservationKind: observationKind,
		MessageKind:     d.observedMessageKind(m),
		ReplyToMessage:  m.ReplyToMessage != nil,
		IsCommand:       strings.HasPrefix(m.Text, "/"),
		IsForwarded:     m.isForwarded(),
		IsInlineBot:     m.isInlineBot(),
		SenderIsBot:     m.From.IsBot,
	})
	if err != nil {
		d.log.Warn("publish message observed event failed", logger.Error(err),
			logger.Int64("group_id", m.Chat.ID), logger.Int64("message_id", m.MessageID))
	}
}

// observedMessageKind classifies m for MessageObservedEvent using the same
// detection order routeMessage itself uses for structural routing — kept
// as one classification so this can never silently drift from what
// routeMessage actually does with the message.
func (d *Dispatcher) observedMessageKind(m *rawMessage) string {
	switch {
	case m.Poll != nil:
		return "poll"
	case m.Contact != nil:
		return "contact"
	case m.Location != nil:
		return "location"
	case m.Dice != nil:
		return "dice"
	case m.Venue != nil:
		return "venue"
	case m.Game != nil:
		return "game"
	case m.Story != nil:
		return "story"
	case m.Giveaway != nil || m.GiveawayCreated != nil || m.GiveawayWinners != nil || m.GiveawayCompleted != nil:
		return "giveaway"
	case m.Checklist != nil || m.ChecklistTasksDone != nil || m.ChecklistTasksAdded != nil:
		return "checklist"
	}
	if mediaType := d.detectMedia(m); mediaType != "" {
		return mediaType
	}
	if m.Text != "" {
		return "text"
	}
	return "other"
}
