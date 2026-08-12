package dispatcher

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// publishMessageReaction implements Plan 011 §6.2's non-anonymous reaction
// event. Gated on d.publishReactionEvents (disabled by default) and, like
// MessageObservedEvent, group/supergroup only. Best-effort — never returns
// an error, since reaction updates carry no moderation decision for
// route() to act on either way.
func (d *Dispatcher) publishMessageReaction(ctx context.Context, r *rawMessageReaction) {
	if !d.publishReactionEvents {
		return
	}
	if r.Chat.Type != "group" && r.Chat.Type != "supergroup" {
		return
	}
	err := d.pub.Publish(ctx, models.SubjectMessageReactionChanged, models.MessageReactionEvent{
		Envelope:    models.NewEventEnvelope("dispatcher", 0, 0),
		GroupID:     r.Chat.ID,
		MessageID:   r.MessageID,
		OldReaction: reactionKinds(r.OldReaction),
		NewReaction: reactionKinds(r.NewReaction),
		Anonymous:   r.User == nil && r.ActorChat != nil,
		OccurredAt:  time.Unix(r.Date, 0),
	})
	if err != nil {
		d.log.Warn("publish message reaction event failed", logger.Error(err),
			logger.Int64("group_id", r.Chat.ID), logger.Int64("message_id", r.MessageID))
	}
}

// publishMessageReactionCount implements Plan 011 §6.2's anonymous
// reaction-count event — same gating/scope rules as publishMessageReaction.
func (d *Dispatcher) publishMessageReactionCount(ctx context.Context, r *rawMessageReactionCount) {
	if !d.publishReactionEvents {
		return
	}
	if r.Chat.Type != "group" && r.Chat.Type != "supergroup" {
		return
	}
	items := make([]models.ReactionCountItem, len(r.Reactions))
	for i, rc := range r.Reactions {
		items[i] = models.ReactionCountItem{Kind: reactionKind(rc.Type), Count: rc.TotalCount}
	}
	err := d.pub.Publish(ctx, models.SubjectMessageReactionCountChanged, models.MessageReactionCountEvent{
		Envelope:   models.NewEventEnvelope("dispatcher", 0, 0),
		GroupID:    r.Chat.ID,
		MessageID:  r.MessageID,
		Reactions:  items,
		OccurredAt: time.Unix(r.Date, 0),
	})
	if err != nil {
		d.log.Warn("publish message reaction count event failed", logger.Error(err),
			logger.Int64("group_id", r.Chat.ID), logger.Int64("message_id", r.MessageID))
	}
}

// reactionKinds maps a slice of rawReactionType via reactionKind.
func reactionKinds(rts []rawReactionType) []string {
	out := make([]string, len(rts))
	for i, rt := range rts {
		out[i] = reactionKind(rt)
	}
	return out
}
