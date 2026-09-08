package actionworker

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

// messagereceiptbatch.go implements Lever 2 batching's Bucket C item 3
// (this task): the same "instead of N writes, one batched write, then find
// out which ones succeeded/failed" pattern
// services/dispatcher/dispatcher/groupmemberbatch.go already established.
// recordMessageReceipt (messagereceipt.go) publishes one
// models.MessageReceiptRecordedEvent per successful bot send carrying an
// auto-delete lifetime instead of writing to Postgres inline. This file's
// consumer pulls up to messageReceiptBatchSize of those (or waits up to
// messageReceiptBatchMaxWait, whichever comes first) and writes them as one
// Postgres transaction via pgstore.CreateMessageReceiptBatch, then
// Acks/Naks each NATS message individually based on that transaction's own
// per-row result.
//
// Placement: action-worker itself — it is the sole caller of
// pgstore.CreateMessageReceipt anywhere in this repo, so it already owns
// every piece of wiring this needs. This does NOT share a
// consumer/subject/batch-write implementation with command-handler's own
// ModerationEvidenceRecordedEvent batching (moderationevidencebatch.go):
// investigated and rejected on two independent grounds this task asked to
// check explicitly —
//   - Different services: action-worker publishes/consumes this event,
//     command-handler publishes/consumes that one. Sharing would mean one
//     service reaching into the other's JetStream consumer or Postgres
//     writer, a cross-service coupling this codebase has no precedent for
//     and no reason to introduce here.
//   - Different write shapes even if they were the same service:
//     RecordModerationEvidenceBatch writes one INSERT per row into
//     moderation_evidence; CreateMessageReceiptBatch writes a
//     read-then-maybe-two-INSERTs sequence per row (duplicate-ActionID
//     check, receipt insert, conditional paired cleanup-job insert) into
//     two different tables. A single shared batch-write implementation
//     would need a branch per event type inside the loop, which is exactly
//     the "duplicated logic wearing one name" anti-pattern separate
//     consumers avoid — two independent, single-purpose implementations
//     (this file and moderationevidencebatch.go) is the simpler design.
const messageReceiptBatchConsumerName = "action-worker-message-receipt-batch"

var (
	messageReceiptBatchSizeObserved = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "actionworker_message_receipt_batch_size",
		Help:    "Number of MessageReceiptRecordedEvent messages collected per batch-write attempt",
		Buckets: []float64{1, 5, 10, 25, 50, 100, 200},
	})
	messageReceiptBatchRowResult = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "actionworker_message_receipt_batch_row_result_total",
		Help: "Per-row outcome of the message-receipt batch write",
	}, []string{"result"}) // acked|nakked|malformed
	messageReceiptBatchWriteFailures = promauto.NewCounter(prometheus.CounterOpts{
		Name: "actionworker_message_receipt_batch_write_failures_total",
		Help: "Whole-batch Postgres write failures (every message in the batch Nak'd for redelivery)",
	})
)

// runMessageReceiptBatchConsumer registers the durable pull consumer and
// runs its Fetch loop until ctx is done. Called from Start() in its own
// goroutine, side by side with the existing priority-queue consumers.
func (w *Worker) runMessageReceiptBatchConsumer(ctx context.Context) {
	cons, err := w.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name:          messageReceiptBatchConsumerName,
		Durable:       messageReceiptBatchConsumerName,
		FilterSubject: models.SubjectMessageReceiptRecorded,
		AckPolicy:     jetstream.AckExplicitPolicy,
		// AckWait is its own (longer) knob, not w.cfg.AckWait (the action
		// queue consumers' own) — same reasoning as dispatcher's
		// groupMemberBatchAckWait: a batch holds every one of its messages
		// un-acked for the whole Fetch-then-write cycle.
		AckWait:    w.messageReceiptBatchAckWait,
		MaxDeliver: w.cfg.MaxDeliver,
		// MaxAckPending must cover at least one full in-flight Fetch batch —
		// see New()'s own clamp, same reasoning as groupMemberBatchMaxAckPending.
		MaxAckPending: w.messageReceiptBatchMaxAckPending,
	})
	if err != nil {
		// Best-effort infrastructure for an already-best-effort feature
		// (message-lifecycle bookkeeping — see messagereceipt.go's own doc
		// comment) — a registration failure here must not crash the whole
		// action-worker process, which still needs to execute real
		// moderation actions via its priority queue consumers.
		w.log.Error("message receipt batch: consumer registration failed, batching disabled for this process lifetime", logger.Error(err))
		return
	}

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		batch, err := cons.Fetch(w.messageReceiptBatchSize, jetstream.FetchMaxWait(w.messageReceiptBatchMaxWait))
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			w.log.Warn("message receipt batch: fetch failed", logger.Error(err))
			continue
		}

		var msgs []jetstream.Msg
		for msg := range batch.Messages() {
			msgs = append(msgs, msg)
		}
		if err := batch.Error(); err != nil {
			w.log.Warn("message receipt batch: batch delivery reported an error", logger.Error(err), logger.Int("messages_received", len(msgs)))
		}
		if len(msgs) == 0 {
			continue
		}

		w.processMessageReceiptBatch(ctx, msgs)
	}
}

// processMessageReceiptBatch unmarshals every message, writes the valid
// ones as one Postgres transaction via CreateMessageReceiptBatch, and
// Acks/Naks each message individually based on that transaction's own
// per-row result — never "ack the whole batch or nothing".
func (w *Worker) processMessageReceiptBatch(ctx context.Context, msgs []jetstream.Msg) {
	messageReceiptBatchSizeObserved.Observe(float64(len(msgs)))

	requests := make([]pgstore.MessageReceiptBatchRequest, 0, len(msgs))
	valid := make([]jetstream.Msg, 0, len(msgs))
	for _, msg := range msgs {
		var evt models.MessageReceiptRecordedEvent
		if err := json.Unmarshal(msg.Data(), &evt); err != nil {
			// A malformed payload will never succeed no matter how many
			// times JetStream redelivers it — Term it (not Nak).
			w.log.Error("message receipt batch: unmarshal failed, terminating message", logger.Error(err))
			_ = msg.Term()
			messageReceiptBatchRowResult.WithLabelValues("malformed").Inc()
			continue
		}

		receipt := pgstore.TelegramMessageReceipt{
			ActionID:     evt.ActionID,
			ChatID:       evt.ChatID,
			MessageID:    evt.MessageID,
			SenderBotID:  evt.SenderBotID,
			Surface:      evt.Surface,
			SentAt:       time.Unix(evt.SentAtUnix, 0).UTC(),
			LifetimeMode: evt.LifetimeMode,
			ThreadID:     evt.ThreadID,
		}
		if evt.DeleteDueAtUnix != 0 {
			due := time.Unix(evt.DeleteDueAtUnix, 0).UTC()
			receipt.DeleteDueAt = &due
		}
		requests = append(requests, pgstore.MessageReceiptBatchRequest{
			Receipt:       receipt,
			DeadlineAfter: time.Duration(evt.DeadlineAfterSecs) * time.Second,
		})
		valid = append(valid, msg)
	}
	if len(requests) == 0 {
		return
	}

	if w.pg == nil {
		// No Postgres configured at all for this process — Nak every
		// message so this is a visible, retried no-op rather than a
		// silent drop.
		for _, msg := range valid {
			_ = msg.Nak()
			messageReceiptBatchRowResult.WithLabelValues("nakked").Inc()
		}
		return
	}

	succeeded, err := w.pg.CreateMessageReceiptBatch(ctx, requests)
	if err != nil {
		// Postgres unreachable (or some other whole-transaction failure):
		// every message in this batch Naks — not silently dropped — so
		// JetStream redelivers the whole batch later. NakWithDelay avoids
		// hot-looping Fetch-fail-Nak-Fetch against a Postgres outage that
		// will take more than an instant to recover from.
		w.log.Warn("message receipt batch: batch write failed, nak-ing whole batch for redelivery",
			logger.Error(err), logger.Int("batch_size", len(valid)))
		messageReceiptBatchWriteFailures.Inc()
		for _, msg := range valid {
			_ = msg.NakWithDelay(messageReceiptBatchWriteFailureNakDelay)
			messageReceiptBatchRowResult.WithLabelValues("nakked").Inc()
		}
		return
	}

	for i, msg := range valid {
		if succeeded[i] {
			_ = msg.Ack()
			messageReceiptBatchRowResult.WithLabelValues("acked").Inc()
		} else {
			// This one row's own SAVEPOINT rolled back (e.g. a genuine
			// (chat_id, message_id) collision) while every other row in the
			// same transaction committed — plain Nak (instant redelivery),
			// not delayed.
			_ = msg.Nak()
			messageReceiptBatchRowResult.WithLabelValues("nakked").Inc()
		}
	}
}

// messageReceiptBatchWriteFailureNakDelay bounds how long a whole-batch Nak
// (Postgres unreachable) waits before JetStream tries redelivering — see
// its use above. Same value as dispatcher's groupMemberBatchWriteFailureNakDelay.
const messageReceiptBatchWriteFailureNakDelay = 5 * time.Second
