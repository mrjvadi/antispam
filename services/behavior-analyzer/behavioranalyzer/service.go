// Package behavioranalyzer consumes models.BehaviorSignalEvent
// (plan 008 §7) and maintains the PostgreSQL behavior aggregates
// (shared/pgstore/behavior.go) — the one service that owns this state, per
// prog.md §16's "independent state ownership" criterion for a new
// microservice. It never touches Telegram, Mongo, or Redis: every signal
// arrives already stripped of raw message text by its producer.
package behavioranalyzer

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nats-io/nats.go/jetstream"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

type Service struct {
	js  jetstream.JetStream
	pg  *pgstore.Store
	cfg sharedcfg.NATSConfig
	log *logger.Logger
}

func New(js jetstream.JetStream, pg *pgstore.Store, cfg sharedcfg.NATSConfig, log *logger.Logger) *Service {
	return &Service{js: js, pg: pg, cfg: cfg, log: log}
}

func (s *Service) Name() string { return "behavior-analyzer" }

func (s *Service) Start(ctx context.Context) error {
	cons, err := s.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name:          "behavior-analyzer",
		Durable:       "behavior-analyzer",
		FilterSubject: models.SubjectBehaviorSignal,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       s.cfg.AckWait,
		MaxDeliver:    s.cfg.MaxDeliver,
		MaxAckPending: s.cfg.MaxAckPending,
	})
	if err != nil {
		return fmt.Errorf("consumer: %w", err)
	}

	s.log.Info("behavior-analyzer started")
	cc, err := cons.Consume(func(msg jetstream.Msg) { s.handle(ctx, msg) })
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	defer cc.Stop()
	<-ctx.Done()
	return nil
}

func (s *Service) handle(ctx context.Context, msg jetstream.Msg) {
	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "handle")
	defer span.End()

	var event models.BehaviorSignalEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		_ = msg.Term()
		return
	}
	if event.UserID == 0 {
		// Malformed/unresolvable — deterministic, not worth retrying.
		_ = msg.Term()
		return
	}

	var err error
	if event.SignalType == models.SignalMessageSeen {
		// The extremely-high-volume path: bump counters only, no
		// behavior_incidents row (see RecordBehaviorMessage's own doc).
		err = s.pg.RecordBehaviorMessage(ctx, event.UserID, event.GroupID)
	} else {
		err = s.pg.RecordBehaviorIncident(ctx, pgstore.BehaviorIncidentInput{
			UserID:      event.UserID,
			GroupID:     event.GroupID,
			SignalType:  event.SignalType,
			Weight:      event.Weight,
			Severity:    severityFor(event.SignalType),
			Confidence:  event.Confidence,
			RuleName:    event.RuleName,
			EvidenceRef: evidenceRefFor(event),
			Metadata:    event.Metadata,
		})
	}
	if err != nil {
		s.log.Warn("behavior-analyzer: record failed", logger.Error(err), logger.String("signal", event.SignalType))
		_ = msg.Nak()
		return
	}
	_ = msg.Ack()
}

// severityFor gives every incident a plain default severity when the
// producer didn't already classify it — behavior incidents are
// aggregation input, not a moderation decision on their own (that
// authority stays with whatever Rule/action already fired; this only
// records that it happened), so a coarse 1/2/3 matching models.Violation's
// own scale is enough.
func severityFor(signalType string) int {
	switch signalType {
	case models.SignalBanReceived, models.SignalRaidParticipant, models.SignalInviteAbuse:
		return 3
	case models.SignalWarnReceived, models.SignalCaptchaFailed, models.SignalNSFWHit:
		return 2
	default:
		return 1
	}
}

// evidenceRefFor points at existing evidence this incident is *about*
// rather than duplicating it — a text hash is the only stable, non-content
// reference BehaviorSignalEvent already carries.
func evidenceRefFor(event models.BehaviorSignalEvent) string {
	if event.TextHash != "" {
		return "hash:" + event.TextHash
	}
	return ""
}
