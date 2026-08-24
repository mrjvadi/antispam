package giservice

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/botregistry"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/groupintel"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// Service is Plan 011 §18 Phase C item 1's durable consumer + item 4's
// read-only local-profile assembly. Its own child plan
// (plans/060-groupintel-service-scaffold.md) is the authoritative record
// of what this type does and does not do.
type Service struct {
	js    jetstream.JetStream
	redis *redisstore.Store
	bots  *botregistry.Store // may be nil in a test harness that doesn't wire it — LocalProfile degrades gracefully, see its own doc comment
	cfg   *Config
	nats  sharedcfg.NATSConfig
	log   *logger.Logger
}

// New wires a Service. cfg must already be validated (cfg.Validate, or
// LoadConfig which calls it) — Service itself does not re-validate, since
// §18 Phase C item 5's fail-fast contract belongs at startup (cmd/main.go),
// not scattered across every method that happens to read a Config field.
func New(js jetstream.JetStream, redis *redisstore.Store, bots *botregistry.Store, cfg *Config, natsCfg sharedcfg.NATSConfig, log *logger.Logger) *Service {
	return &Service{js: js, redis: redis, bots: bots, cfg: cfg, nats: natsCfg, log: log}
}

func (s *Service) Name() string { return "group-intelligence" }

// Start creates (or reattaches to) group-intelligence's durable JetStream
// consumer on v1.tg.message.observed and blocks until ctx is cancelled —
// the same Start/CreateOrUpdateConsumer/Consume/handle shape every other
// durable consumer in this codebase uses (see
// services/sybil-detection/sybil/detector.go's own Start, the shape this
// was copied from). Durable/Name are the literal "group-intelligence" —
// matching sybil-detection's own hardcoded-literal precedent rather than
// driving them off cfg.ConsumerName (which, same as sybil.Config's own
// ConsumerName field, exists for startup logging only).
func (s *Service) Start(ctx context.Context) error {
	cons, err := s.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name: "group-intelligence", Durable: "group-intelligence",
		FilterSubject: models.SubjectMessageObserved,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       s.nats.AckWait,
		MaxDeliver:    s.nats.MaxDeliver,
		MaxAckPending: s.nats.MaxAckPending,
	})
	if err != nil {
		return fmt.Errorf("consumer: %w", err)
	}

	s.log.Info("group-intelligence started",
		logger.String("consumer", s.cfg.ConsumerName),
		logger.Duration("window_bucket_size", s.cfg.WindowBucketSize),
	)
	cc, err := cons.Consume(func(msg jetstream.Msg) { s.handle(ctx, msg) })
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	defer cc.Stop()
	<-ctx.Done()
	return nil
}

func (s *Service) handle(ctx context.Context, msg jetstream.Msg) {
	start := time.Now()
	defer func() { handleDuration.Observe(time.Since(start).Seconds()) }()

	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "handle")
	defer span.End()

	var event models.MessageObservedEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		eventsUnmarshalFailed.Inc()
		_ = msg.Term()
		return
	}

	s.observe(ctx, event)
	_ = msg.Ack()
}

// observe records one MessageObservedEvent via redisstore.GIObserveEvent.
// Group Intelligence is explicitly noncritical (§8.4): every error path
// here logs and returns, never blocks Ack (handle always Acks right after
// this returns, regardless of outcome) — a lost or failed observation is
// an analytics gap, never a moderation-path failure, and this consumer
// doesn't sit anywhere near a moderation/action decision to begin with.
func (s *Service) observe(ctx context.Context, event models.MessageObservedEvent) {
	// Defensive re-check only — LoadConfig's Validate already fails the
	// whole service fast at startup on a missing key (§18 Phase C item
	// 5), so this branch is not expected to ever fire in a correctly
	// started process. It exists so a future refactor that constructs a
	// Service with a zero-value Config directly (bypassing LoadConfig,
	// e.g. from a test) fails the same safe way every other Redis error
	// here does — log and skip, never panic or block — rather than
	// GIObserveEventInput.validate()'s own generic "hmac key is required"
	// error, which would work but wouldn't be as clearly attributable at
	// the log site.
	if len(s.cfg.HMACKey) == 0 {
		eventsSkippedNoKey.Inc()
		s.log.Warn("group-intelligence: hmac key not configured, skipping event",
			logger.Int64("group_id", event.GroupID))
		return
	}

	in := redisstore.GIObserveEventInput{
		GroupID:      event.GroupID,
		EventID:      event.Envelope.EventID,
		UserID:       event.UserID,
		HMACKey:      s.cfg.HMACKey,
		WindowBucket: windowBucket(event.OccurredAt, s.cfg.WindowBucketSize),

		DedupTTL:   s.cfg.DedupTTL,
		ActiveTTL:  s.cfg.ActiveTTL,
		BucketTTL:  s.cfg.BucketTTL,
		UsercapTTL: s.cfg.UsercapTTL,
		PerUserCap: s.cfg.PerUserCap,

		ObservationKind: event.ObservationKind,
		MessageKind:     event.MessageKind,
		ReplyToMessage:  event.ReplyToMessage,
		IsCommand:       event.IsCommand,
		IsForwarded:     event.IsForwarded,
		IsInlineBot:     event.IsInlineBot,
		HourOfWeek:      groupintel.ExtractHourOfWeek(event.OccurredAt),
	}

	res, err := s.redis.GIObserveEvent(ctx, in)
	if err != nil {
		eventsFailed.Inc()
		s.log.Warn("group-intelligence: observe event failed", logger.Error(err),
			logger.Int64("group_id", event.GroupID), logger.Int64("message_id", event.MessageID))
		return
	}

	eventsObserved.WithLabelValues(string(res.Status)).Inc()
}
