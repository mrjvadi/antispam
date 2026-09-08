package cmdhandler

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// moderationevidencebatch.go implements Lever 2 batching's Bucket C item 2
// (this task): the same "instead of N writes, one batched write, then find
// out which ones succeeded/failed" pattern
// services/dispatcher/dispatcher/groupmemberbatch.go already established.
// recordModerationEvidence (moderationevidence.go) publishes one
// models.ModerationEvidenceRecordedEvent per manual admin action instead of
// writing to Postgres inline. This file's consumer pulls up to
// moderationEvidenceBatchSize of those (or waits up to
// moderationEvidenceBatchMaxWait, whichever comes first) and writes them as
// one Postgres transaction via pgstore.RecordModerationEvidenceBatch, then
// Acks/Naks each NATS message individually based on that transaction's own
// per-row result.
//
// Placement: command-handler itself — it is the sole caller of
// pgstore.RecordModerationEvidence anywhere in this repo (a repo-wide grep
// found no call site in action-worker, despite action-worker being the one
// that actually executes the resulting ban/mute/kick/warn against
// Telegram — recordModerationEvidence is command-handler's own learning
// bookkeeping about the admin's command, not action-worker's execution of
// it), so command-handler already owns every piece of wiring this needs
// (pgstore, NATS) with no cross-service dependency to introduce. This does
// NOT share a consumer/subject with action-worker's own
// MessageReceiptRecordedEvent batching (messagereceiptbatch.go): they are
// different services, writing to different tables
// (moderation_evidence vs. telegram_message_receipts/message_cleanup_jobs)
// with different row shapes — there is no shared infrastructure to
// consolidate, only two independent instances of the same pattern.
const moderationEvidenceBatchConsumerName = "command-handler-moderation-evidence-batch"

var (
	moderationEvidenceBatchSizeObserved = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "cmdhandler_moderation_evidence_batch_size",
		Help:    "Number of ModerationEvidenceRecordedEvent messages collected per batch-write attempt",
		Buckets: []float64{1, 5, 10, 25, 50, 100},
	})
	moderationEvidenceBatchRowResult = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "cmdhandler_moderation_evidence_batch_row_result_total",
		Help: "Per-row outcome of the moderation-evidence batch write",
	}, []string{"result"}) // acked|nakked|malformed
	moderationEvidenceBatchWriteFailures = promauto.NewCounter(prometheus.CounterOpts{
		Name: "cmdhandler_moderation_evidence_batch_write_failures_total",
		Help: "Whole-batch Postgres write failures (every message in the batch Nak'd for redelivery)",
	})
)

// runModerationEvidenceBatchConsumer registers the durable pull consumer
// and runs its Fetch loop until ctx is done. Called from Start() in its own
// goroutine, side by side with the existing command/panel consumers.
func (h *Handler) runModerationEvidenceBatchConsumer(ctx context.Context) {
	cons, err := h.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name:          moderationEvidenceBatchConsumerName,
		Durable:       moderationEvidenceBatchConsumerName,
		FilterSubject: models.SubjectModerationEvidenceRecorded,
		AckPolicy:     jetstream.AckExplicitPolicy,
		// AckWait is its own (longer) knob, not h.cfg.AckWait (the command/
		// panel consumers' own) — same reasoning as dispatcher's
		// groupMemberBatchAckWait: a batch holds every one of its messages
		// un-acked for the whole Fetch-then-write cycle.
		AckWait:    h.moderationEvidenceBatchAckWait,
		MaxDeliver: h.cfg.MaxDeliver,
		// MaxAckPending must cover at least one full in-flight Fetch batch —
		// see New()'s own clamp, same reasoning as groupMemberBatchMaxAckPending.
		MaxAckPending: h.moderationEvidenceBatchMaxAckPending,
	})
	if err != nil {
		// Best-effort infrastructure for an already-best-effort feature
		// (moderation-evidence learning bookkeeping) — a registration
		// failure here must not crash the whole command-handler process,
		// which still needs to run its own command/panel consumers.
		h.log.Error("moderation evidence batch: consumer registration failed, batching disabled for this process lifetime", logger.Error(err))
		return
	}

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		batch, err := cons.Fetch(h.moderationEvidenceBatchSize, jetstream.FetchMaxWait(h.moderationEvidenceBatchMaxWait))
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			h.log.Warn("moderation evidence batch: fetch failed", logger.Error(err))
			continue
		}

		var msgs []jetstream.Msg
		for msg := range batch.Messages() {
			msgs = append(msgs, msg)
		}
		if err := batch.Error(); err != nil {
			h.log.Warn("moderation evidence batch: batch delivery reported an error", logger.Error(err), logger.Int("messages_received", len(msgs)))
		}
		if len(msgs) == 0 {
			continue
		}

		h.processModerationEvidenceBatch(ctx, msgs)
	}
}

// processModerationEvidenceBatch unmarshals every message, writes the valid
// ones as one Postgres transaction via RecordModerationEvidenceBatch, and
// Acks/Naks each message individually based on that transaction's own
// per-row result — never "ack the whole batch or nothing".
func (h *Handler) processModerationEvidenceBatch(ctx context.Context, msgs []jetstream.Msg) {
	moderationEvidenceBatchSizeObserved.Observe(float64(len(msgs)))

	evidences := make([]pgstore.ModerationEvidence, 0, len(msgs))
	valid := make([]jetstream.Msg, 0, len(msgs))
	for _, msg := range msgs {
		var evt models.ModerationEvidenceRecordedEvent
		if err := json.Unmarshal(msg.Data(), &evt); err != nil {
			// A malformed payload will never succeed no matter how many
			// times JetStream redelivers it — Term it (not Nak).
			h.log.Error("moderation evidence batch: unmarshal failed, terminating message", logger.Error(err))
			_ = msg.Term()
			moderationEvidenceBatchRowResult.WithLabelValues("malformed").Inc()
			continue
		}
		evidences = append(evidences, pgstore.ModerationEvidence{
			GroupID:   evt.GroupID,
			UserID:    evt.UserID,
			AdminID:   evt.AdminID,
			Action:    evt.Action,
			BotMissed: evt.BotMissed,
			Features:  evt.Features,
		})
		valid = append(valid, msg)
	}
	if len(evidences) == 0 {
		return
	}

	if h.pg == nil {
		// No Postgres configured at all for this process — Nak every
		// message so this is a visible, retried no-op rather than a
		// silent drop.
		for _, msg := range valid {
			_ = msg.Nak()
			moderationEvidenceBatchRowResult.WithLabelValues("nakked").Inc()
		}
		return
	}

	succeeded, err := h.pg.RecordModerationEvidenceBatch(ctx, evidences)
	if err != nil {
		// Postgres unreachable (or some other whole-transaction failure):
		// every message in this batch Naks — not silently dropped — so
		// JetStream redelivers the whole batch later. NakWithDelay avoids
		// hot-looping Fetch-fail-Nak-Fetch against a Postgres outage that
		// will take more than an instant to recover from.
		h.log.Warn("moderation evidence batch: batch write failed, nak-ing whole batch for redelivery",
			logger.Error(err), logger.Int("batch_size", len(valid)))
		moderationEvidenceBatchWriteFailures.Inc()
		for _, msg := range valid {
			_ = msg.NakWithDelay(moderationEvidenceBatchWriteFailureNakDelay)
			moderationEvidenceBatchRowResult.WithLabelValues("nakked").Inc()
		}
		return
	}

	for i, msg := range valid {
		if succeeded[i] {
			_ = msg.Ack()
			moderationEvidenceBatchRowResult.WithLabelValues("acked").Inc()
		} else {
			// This one row's own SAVEPOINT rolled back while every other
			// row in the same transaction committed — plain Nak (instant
			// redelivery), not delayed.
			_ = msg.Nak()
			moderationEvidenceBatchRowResult.WithLabelValues("nakked").Inc()
		}
	}
}

// moderationEvidenceBatchWriteFailureNakDelay bounds how long a whole-batch
// Nak (Postgres unreachable) waits before JetStream tries redelivering —
// see its use above. Same value as dispatcher's
// groupMemberBatchWriteFailureNakDelay.
const moderationEvidenceBatchWriteFailureNakDelay = 5 * time.Second
