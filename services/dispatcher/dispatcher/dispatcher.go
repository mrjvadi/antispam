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
	js    jetstream.JetStream
	pub   *publisher.Publisher
	redis *redisstore.Store
	pg    *pgstore.Store
	// settings is groupsettings.SettingsGetter rather than the concrete
	// *Store — every caller today (services/dispatcher/cmd/main.go,
	// work.go) hands this the real *groupsettings.Store; the interface
	// exists so a test can inject a fake with no real Mongo/Redis behind
	// it. (Plan 091 phase 3 item 2 briefly wrapped this in an in-process
	// *groupsettings.LocalCache decorator; removed 2026-09-07 as redundant
	// with the Redis cache-aside already inside Store.Get itself — see
	// SettingsGetter's own doc comment in shared/groupsettings/store.go.)
	settings groupsettings.SettingsGetter
	// botPerms is plan 091 phase 3 item 3's short-TTL cache in front of
	// isRegisteredBot's own GetBotGroupPermissions call — see
	// botpermscache.go. Redis-backed as of 2026-09-07 (was in-process,
	// flagged as a cross-instance-state violation): unlike settings above,
	// no pre-existing Redis cache sat in front of GetBotGroupPermissions at
	// this call site, so this is genuine new caching, not redundant with
	// anything. Never nil (New always constructs one, even at
	// DISPATCHER_BOT_PERMS_CACHE_TTL=0, which just makes every get() call
	// pass straight through).
	botPerms *botPermsCache
	cfg      sharedcfg.NATSConfig
	dedupTTL time.Duration
	// groupMemberSeenTTL throttles recordGroupMember's publishes — see
	// shared/redisstore's TryClaimGroupMemberSeen.
	groupMemberSeenTTL time.Duration
	// groupMemberBatchSize/groupMemberBatchMaxWait are the batch consumer's
	// (groupmemberbatch.go) two thresholds, whichever comes first: up to
	// this many GroupMemberSeenEvent messages per Fetch, or this long
	// waiting for them. Defaults (200 / 300ms) need no day-one tuning —
	// correctness (one Postgres transaction per Fetch, per-row
	// Ack/Nak) does not depend on either value; only fleet-wide write
	// throughput does, dialed up later exactly like every other "ship
	// dark" knob this plan already introduced (DISPATCHER_WORKER_COUNT
	// etc.).
	groupMemberBatchSize    int
	groupMemberBatchMaxWait time.Duration
	// groupMemberBatchAckWait is its own (longer than d.cfg.AckWait) knob:
	// a batch holds every one of its messages un-acked for the whole
	// Fetch-then-Postgres-write cycle, which — unlike a single raw-update
	// message's own routing — can take meaningfully longer, especially if
	// several rows in the batch each wait out
	// pgstore.GroupMemberBatchLockTimeout before failing. Default 60s
	// comfortably covers a worst-case full batch of lock-timeouts
	// (200 rows × 3s default lock timeout would be 600s if fully
	// serialized, but SAVEPOINT failures are the rare case, not the norm —
	// 60s is deliberately generous for the common case, not a tight
	// worst-case bound).
	groupMemberBatchAckWait time.Duration
	// groupMemberBatchMaxAckPending is clamped to at least
	// groupMemberBatchSize in New() — JetStream refuses to hand out more
	// than this many outstanding un-acked messages, so a value smaller
	// than the batch size would silently shrink every Fetch below what
	// groupMemberBatchSize asks for.
	groupMemberBatchMaxAckPending int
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

func New(js jetstream.JetStream, pub *publisher.Publisher, redis *redisstore.Store, pg *pgstore.Store, settings groupsettings.SettingsGetter, cfg sharedcfg.NATSConfig, log *logger.Logger) *Dispatcher {
	// botPermsRedis must stay a genuinely nil interface (not a non-nil
	// interface wrapping a nil *redisstore.Store) when redis is nil, or
	// botPermsCache.get's own c.redis == nil guard can't catch it — Go's
	// classic "typed nil in an interface is not == nil" trap. No caller
	// passes a nil redis today (work.go/cmd/main.go both always wire a
	// live, ping-checked *redisstore.Store), but botPerms.get is reached
	// any time d.pg != nil regardless of redis, so this stays correct even
	// if that ever changes.
	var botPermsRedis botGroupPermsCacheStore
	if redis != nil {
		botPermsRedis = redis
	}

	// groupMemberBatchMaxAckPending is clamped to at least
	// groupMemberBatchSize — see the struct field's own doc comment.
	groupMemberBatchSize := sharedcfg.Int("GROUP_MEMBER_BATCH_SIZE", 200)
	if groupMemberBatchSize < 1 {
		groupMemberBatchSize = 1
	}
	groupMemberBatchMaxAckPending := sharedcfg.Int("GROUP_MEMBER_BATCH_MAX_ACK_PENDING", 1000)
	if groupMemberBatchMaxAckPending < groupMemberBatchSize {
		groupMemberBatchMaxAckPending = groupMemberBatchSize
	}

	return &Dispatcher{
		js:                            js,
		pub:                           pub,
		redis:                         redis,
		pg:                            pg,
		settings:                      settings,
		botPerms:                      newBotPermsCache(pg, botPermsRedis, sharedcfg.Duration("DISPATCHER_BOT_PERMS_CACHE_TTL", defaultBotPermsCacheTTL)),
		cfg:                           cfg,
		dedupTTL:                      sharedcfg.Duration("REDIS_UPDATE_DEDUP_TTL", 120*time.Second),
		groupMemberSeenTTL:            sharedcfg.Duration("GROUP_MEMBER_SEEN_TTL", 30*time.Minute),
		groupMemberBatchSize:          groupMemberBatchSize,
		groupMemberBatchMaxWait:       sharedcfg.Duration("GROUP_MEMBER_BATCH_MAX_WAIT", 300*time.Millisecond),
		groupMemberBatchAckWait:       sharedcfg.Duration("GROUP_MEMBER_BATCH_ACK_WAIT", 60*time.Second),
		groupMemberBatchMaxAckPending: groupMemberBatchMaxAckPending,
		publishObservedEvents:         sharedcfg.Bool("DISPATCHER_PUBLISH_OBSERVED_EVENTS", false),
		publishReactionEvents:         sharedcfg.Bool("DISPATCHER_PUBLISH_REACTION_EVENTS", false),
		log:                           log,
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

	// Bounded worker pool (plan 091 Phase 1): Consume's callback below is now
	// a thin producer that just enqueues msg — the actual d.route(ctx, msg)
	// + Ack/Nak work happens in workerCount goroutines pulled from
	// workerpool.go. DISPATCHER_WORKER_COUNT defaults to 1, at which this is
	// behaviorally identical to the old direct-call shape (same ordering,
	// same one-message-at-a-time processing) — raising it is an explicit,
	// separate operator decision, not a side effect of this refactor.
	workerCount := sharedcfg.Int("DISPATCHER_WORKER_COUNT", 1)
	if workerCount < 1 {
		workerCount = 1
	}
	pool := newWorkerPool(workerCount*2, d.log)
	pool.start(ctx, workerCount, d.route)

	// Second, independent JetStream consumer (plan 091 phase 3 item 4) —
	// same "one Consume/Fetch loop per data path" shape message-analyzer
	// already uses for its own text/media consumer pair. Runs in its own
	// goroutine so a slow or stalled batch write never blocks the
	// raw-update pool above, and vice versa.
	groupMemberBatchDone := make(chan struct{})
	go func() {
		defer close(groupMemberBatchDone)
		d.runGroupMemberBatchConsumer(ctx)
	}()

	d.log.Info("dispatcher started", logger.Int("worker_count", workerCount))

	cc, err := cons.Consume(func(msg jetstream.Msg) {
		pool.submit(ctx, msg)
	})
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	defer cc.Stop()
	<-ctx.Done()
	// Stop feeding the pool, close its channel, and wait for every
	// in-flight worker to finish (ack/nak) its current message before
	// returning — cc.Stop() (deferred above) must only run after that, so
	// no in-flight message's ack/nak is ever dropped on shutdown.
	pool.closeAndWait()
	// Same reasoning for the batch consumer: its own loop notices
	// ctx.Done() (bounded by groupMemberBatchMaxWait between checks) and
	// finishes any in-flight Ack/Nak calls before this returns.
	<-groupMemberBatchDone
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
