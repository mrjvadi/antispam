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
	"sync"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// pendingSeen is one buffered "message_seen" signal awaiting a batch
// flush — msg is kept unacked until its batch's write actually succeeds,
// same at-least-once guarantee the unbuffered per-message path already
// had (see flushSeen's own doc comment).
type pendingSeen struct {
	userID, groupID int64
	msg             jetstream.Msg
}

type Service struct {
	js  jetstream.JetStream
	pg  *pgstore.Store
	cfg sharedcfg.NATSConfig
	log *logger.Logger

	// seenMu/seenBuf/seenFlushSize/seenFlushEvery back message_seen's batch
	// write path (found 2026-08-17 via a load test: message_seen fires on
	// every single message, not just flagged ones, and the old per-message
	// path cost up to 6 sequential Postgres round trips — by a wide margin
	// the slowest consumer in the whole pipeline under sustained load).
	// Every other signal type keeps the original immediate per-message
	// write+ack (see handle()) — those are comparatively rare and benefit
	// far less from batching than they'd lose in added latency before an
	// incident is durably recorded.
	seenMu         sync.Mutex
	seenBuf        []pendingSeen
	seenFlushSize  int
	seenFlushEvery time.Duration
}

func New(js jetstream.JetStream, pg *pgstore.Store, cfg sharedcfg.NATSConfig, log *logger.Logger) *Service {
	return &Service{
		js:  js,
		pg:  pg,
		cfg: cfg,
		log: log,
		// Defaults chosen to keep worst-case staleness low (a message_seen
		// bump is visible in aggregates within ~200ms even under light
		// traffic) while still collapsing thousands of messages/sec down
		// to a handful of Postgres round trips under real load.
		seenFlushSize:  sharedcfg.Int("BEHAVIOR_SEEN_FLUSH_SIZE", 200),
		seenFlushEvery: sharedcfg.Duration("BEHAVIOR_SEEN_FLUSH_INTERVAL", 200*time.Millisecond),
	}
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

	// Time-based flush: guarantees a partially-filled buffer (traffic too
	// light to ever hit seenFlushSize) still gets written and acked within
	// one interval instead of sitting unacked indefinitely.
	ticker := time.NewTicker(s.seenFlushEvery)
	defer ticker.Stop()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.flushSeen(ctx)
			}
		}
	}()

	<-ctx.Done()
	// Best-effort final flush so a shutdown doesn't strand a full buffer
	// unacked until MaxDeliver's redelivery/AckWait timeout sorts it out —
	// same shape as any other graceful-drain-on-shutdown in this codebase.
	s.flushSeen(context.WithoutCancel(ctx))
	return nil
}

func (s *Service) handle(ctx context.Context, msg jetstream.Msg) {
	start := time.Now()
	defer func() { handleDuration.Observe(time.Since(start).Seconds()) }()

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

	if event.SignalType == models.SignalMessageSeen {
		s.bufferSeen(ctx, event, msg)
		return
	}

	err := s.pg.RecordBehaviorIncident(ctx, pgstore.BehaviorIncidentInput{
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
	if err != nil {
		s.log.Warn("behavior-analyzer: record failed", logger.Error(err), logger.String("signal", event.SignalType))
		_ = msg.Nak()
		return
	}
	_ = msg.Ack()
}

// bufferSeen appends to the pending batch and triggers an immediate flush
// once seenFlushSize is reached — the ticker in Start covers every other
// case (buffer never reaches full size before the next tick).
func (s *Service) bufferSeen(ctx context.Context, event models.BehaviorSignalEvent, msg jetstream.Msg) {
	s.seenMu.Lock()
	s.seenBuf = append(s.seenBuf, pendingSeen{userID: event.UserID, groupID: event.GroupID, msg: msg})
	full := len(s.seenBuf) >= s.seenFlushSize
	s.seenMu.Unlock()
	if full {
		s.flushSeen(ctx)
	}
}

// flushSeen drains the buffer and writes it in one batch. Aggregated in Go
// (per (user, group) pair, since a burst of messages from the same user
// almost always repeats the same pair many times over) before ever
// reaching SQL — RecordBehaviorMessagesBatch's own arrays are then sized
// by distinct-pair-count, not raw message count. On failure, every
// buffered message is Nak'd (redelivered later, same at-least-once
// guarantee as the original per-message path) rather than Ack'd and
// silently losing that batch's counts.
func (s *Service) flushSeen(ctx context.Context) {
	start := time.Now()
	defer func() { flushSeenDuration.Observe(time.Since(start).Seconds()) }()

	s.seenMu.Lock()
	buf := s.seenBuf
	s.seenBuf = nil
	s.seenMu.Unlock()
	if len(buf) == 0 {
		return
	}

	type key struct{ user, group int64 }
	counts := make(map[key]int64, len(buf))
	for _, p := range buf {
		counts[key{p.userID, p.groupID}]++
	}
	entries := make([]pgstore.BehaviorMessageEntry, 0, len(counts))
	for k, c := range counts {
		entries = append(entries, pgstore.BehaviorMessageEntry{UserID: k.user, GroupID: k.group, Count: c})
	}

	if err := s.pg.RecordBehaviorMessagesBatch(ctx, entries); err != nil {
		s.log.Warn("behavior-analyzer: batch write failed", logger.Error(err), logger.Int("batch_size", len(buf)))
		for _, p := range buf {
			_ = p.msg.Nak()
		}
		return
	}
	for _, p := range buf {
		_ = p.msg.Ack()
	}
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
