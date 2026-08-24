package dispatcher

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go/jetstream"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// rawTelegramUpdate covers all possible update shapes from Telegram.

type Dispatcher struct {
	js       jetstream.JetStream
	pub      *publisher.Publisher
	redis    *redisstore.Store
	pg       *pgstore.Store
	settings *groupsettings.Store
	cfg      sharedcfg.NATSConfig
	dedupTTL time.Duration
	// groupMemberSeenTTL throttles recordGroupMember's Postgres writes —
	// see shared/redisstore's TryClaimGroupMemberSeen.
	groupMemberSeenTTL time.Duration
	// publishObservedEvents backs Plan 011 Phase B's MessageObservedEvent —
	// disabled by default (see New()): publishing it fleet-wide would
	// roughly double dispatcher's per-message NATS publish volume for zero
	// present benefit, since no consumer exists yet (Phase C's
	// group-intelligence service is still unbuilt). Matches plan 028's own
	// precedent for any real fleet-wide traffic/behavior change: ship the
	// capability, gate the activation.
	publishObservedEvents bool
	// publishReactionEvents backs Plan 011 §6.2's MessageReactionEvent/
	// MessageReactionCountEvent — disabled by default for the same reason
	// as publishObservedEvents (no consumer exists yet), and additionally
	// gated on the operator having already opted a bot's
	// GATEWAY_ALLOWED_UPDATES into message_reaction/message_reaction_count
	// (plan 028's mechanism) and that bot holding admin rights in the
	// group — without both, these updates never arrive at all, so this
	// flag alone does not make reaction events appear.
	publishReactionEvents bool
	log                   *logger.Logger
}

func New(js jetstream.JetStream, pub *publisher.Publisher, redis *redisstore.Store, pg *pgstore.Store, settings *groupsettings.Store, cfg sharedcfg.NATSConfig, log *logger.Logger) *Dispatcher {
	return &Dispatcher{
		js:                    js,
		pub:                   pub,
		redis:                 redis,
		pg:                    pg,
		settings:              settings,
		cfg:                   cfg,
		dedupTTL:              sharedcfg.Duration("REDIS_UPDATE_DEDUP_TTL", 120*time.Second),
		groupMemberSeenTTL:    sharedcfg.Duration("GROUP_MEMBER_SEEN_TTL", 30*time.Minute),
		publishObservedEvents: sharedcfg.Bool("DISPATCHER_PUBLISH_OBSERVED_EVENTS", false),
		publishReactionEvents: sharedcfg.Bool("DISPATCHER_PUBLISH_REACTION_EVENTS", false),
		log:                   log,
	}
}

func (d *Dispatcher) Name() string { return "dispatcher" }

func (d *Dispatcher) Start(ctx context.Context) error {
	cons, err := d.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name:          "dispatcher",
		Durable:       "dispatcher",
		FilterSubject: models.SubjectRaw,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       d.cfg.AckWait,
		MaxDeliver:    d.cfg.MaxDeliver,
		MaxAckPending: d.cfg.MaxAckPending,
	})
	if err != nil {
		return fmt.Errorf("create consumer: %w", err)
	}

	d.log.Info("dispatcher started")

	cc, err := cons.Consume(func(msg jetstream.Msg) {
		if err := d.route(ctx, msg); err != nil {
			d.log.Warn("dispatcher route failed — retrying raw update", logger.Error(err))
			_ = msg.Nak()
			return
		}
		_ = msg.Ack()
	})
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	defer cc.Stop()
	<-ctx.Done()
	return nil
}

func (d *Dispatcher) route(ctx context.Context, msg jetstream.Msg) error {
	start := time.Now()
	defer func() { routeDuration.Observe(time.Since(start).Seconds()) }()

	// Propagate trace context to all outgoing publishes
	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, _ = tracer.Start(ctx, "route")

	var upd rawTelegramUpdate
	if err := json.Unmarshal(msg.Data(), &upd); err != nil {
		d.log.Error("unmarshal update", logger.Error(err))
		_ = msg.Term()
		return nil
	}

	// botLabel identifies which configured bot (BOT_LABELS/BOT_TOKEN_<LABEL>)
	// this update arrived through — computed once here from the NATS
	// subject dispatcher itself consumed, so every downstream call site
	// (the dedup check below, and TextEvent.BotLabel for the private-chat
	// /panel flow) uses the exact same value.
	botLabel := botLabelFromSubject(msg.Subject())

	// Ingestion-level idempotency (prog.md §20/§32): dedup on the raw
	// Telegram (bot_label, update_id) pair before this update costs any
	// downstream CPU — catches duplicate deliveries such as a poller's
	// getUpdates overlap on restart. This is separate from and runs before
	// the (chat_id, message_id) dedup further downstream in
	// message-analyzer/command-handler.
	if d.redis != nil {
		if dup, err := d.redis.IsDuplicateUpdate(ctx, botLabel, upd.UpdateID, d.dedupTTL); err != nil {
			return err
		} else if dup {
			duplicateUpdatesDropped.Inc()
			_ = msg.Ack()
			return nil
		}
	}

	switch {
	case upd.Message != nil:
		updatesRouted.WithLabelValues("message").Inc()
		return d.routeMessage(ctx, upd.UpdateID, upd.Message, botLabel, observationKindCreated)

	case upd.EditedMessage != nil:
		updatesRouted.WithLabelValues("edited_message").Inc()
		// Treat edited messages same as new for spam/moderation purposes —
		// observationKind only distinguishes them for Plan 011's
		// MessageObservedEvent (see routeMessage), never for moderation
		// routing itself.
		return d.routeMessage(ctx, upd.UpdateID, upd.EditedMessage, botLabel, observationKindEdited)

	case upd.MyChatMember != nil:
		updatesRouted.WithLabelValues("my_chat_member").Inc()
		return d.routeChatMember(ctx, upd.UpdateID, upd.MyChatMember, true)

	case upd.ChatMember != nil:
		updatesRouted.WithLabelValues("chat_member").Inc()
		return d.routeChatMember(ctx, upd.UpdateID, upd.ChatMember, false)

	case upd.CallbackQuery != nil:
		updatesRouted.WithLabelValues("callback_query").Inc()
		return d.routeCallbackQuery(ctx, upd.UpdateID, upd.CallbackQuery)
	case upd.ChannelPost != nil:
		updatesRouted.WithLabelValues("channel_post").Inc()
		return d.routeChannelPost(ctx, upd.UpdateID, upd.ChannelPost)
	case upd.EditedChannelPost != nil:
		updatesRouted.WithLabelValues("edited_channel_post").Inc()
		return d.routeChannelPost(ctx, upd.UpdateID, upd.EditedChannelPost)
	case upd.ChatJoinRequest != nil:
		updatesRouted.WithLabelValues("chat_join_request").Inc()
		return d.pub.Publish(ctx, models.SubjectChatJoinRequest, models.ChatJoinRequestEvent{
			Envelope: models.NewEventEnvelope("dispatcher", upd.UpdateID, resolveBotID(botLabel)),
			UpdateID: upd.UpdateID, ChatID: upd.ChatJoinRequest.Chat.ID,
			UserID: upd.ChatJoinRequest.From.ID, Date: upd.ChatJoinRequest.Date,
		})

	case upd.MessageReaction != nil:
		updatesRouted.WithLabelValues("message_reaction").Inc()
		d.publishMessageReaction(ctx, upd.MessageReaction)
		return nil

	case upd.MessageReactionCount != nil:
		updatesRouted.WithLabelValues("message_reaction_count").Inc()
		d.publishMessageReactionCount(ctx, upd.MessageReactionCount)
		return nil
	}

	return nil
}
