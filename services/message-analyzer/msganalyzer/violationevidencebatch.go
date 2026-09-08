package msganalyzer

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
)

// violationevidencebatch.go implements Lever 2 batching's Bucket C item 1
// (this task): the same "instead of N writes, one batched write, then find
// out which ones succeeded/failed" pattern
// services/dispatcher/dispatcher/groupmemberbatch.go already established
// for Postgres, applied here to Mongo. archiveViolations (analyzer.go)
// publishes one models.ViolationEvidenceRecordedEvent per violation instead
// of writing to Mongo inline; nsfw-scanner's takeAction/handleProfile
// publish to the SAME subject for the exact same reason (see below). This
// file's consumer pulls up to violationEvidenceBatchSize of those (or waits
// up to violationEvidenceBatchMaxWait, whichever comes first) and writes
// them as one Mongo InsertMany call via
// mongostore.SaveViolationEvidenceBatch, then Acks/Naks each NATS message
// individually based on that call's own per-document result.
//
// Placement: message-analyzer, not nsfw-scanner and not a new standalone
// service. Both message-analyzer and nsfw-scanner call
// mongostore.SaveViolationEvidence today, so neither is the exclusive
// producer the way dispatcher is for GroupMemberSeenEvent — this needed an
// explicit decision, not an assumption:
//   - A shared subject/consumer (chosen) beats one consumer per producer:
//     both producers write the exact same ViolationEvidenceDoc shape into
//     the exact same Mongo collection, so two independent batch-write
//     implementations would just be the same SAVEPOINT-equivalent logic
//     duplicated for no reason — pure duplication, not a real separation of
//     concerns.
//   - message-analyzer over nsfw-scanner as the host: message-analyzer is
//     already the heavier of the two producers (every flagged text message
//     goes through it; nsfw-scanner only sees media/profile events), and
//     hosting the consumer here means nsfw-scanner's own publish call needs
//     nothing beyond "publish to this subject" — no new Mongo/pgstore
//     wiring in nsfw-scanner at all, whereas the reverse (hosting in
//     nsfw-scanner) would gain nothing and cost message-analyzer nothing
//     either way. Either service could have hosted it correctness-wise;
//     this is a coin landing on the service this task's own prompt already
//     named first.
//   - A brand-new standalone service was rejected for the same reason
//     groupmemberbatch.go's own doc comment rejects one: it would need its
//     own copy of the Mongo wiring for a single collection's writes, with
//     no other responsibility to justify a new deployable.
const violationEvidenceBatchConsumerName = "message-analyzer-violation-evidence-batch"

var (
	violationEvidenceBatchSizeObserved = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "msganalyzer_violation_evidence_batch_size",
		Help:    "Number of ViolationEvidenceRecordedEvent messages collected per batch-write attempt",
		Buckets: []float64{1, 5, 10, 25, 50, 100, 200},
	})
	violationEvidenceBatchRowResult = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "msganalyzer_violation_evidence_batch_row_result_total",
		Help: "Per-document outcome of the violation-evidence batch write",
	}, []string{"result"}) // acked|nakked|malformed
	violationEvidenceBatchWriteFailures = promauto.NewCounter(prometheus.CounterOpts{
		Name: "msganalyzer_violation_evidence_batch_write_failures_total",
		Help: "Whole-batch Mongo write failures (every message in the batch Nak'd for redelivery)",
	})
)

// runViolationEvidenceBatchConsumer registers the durable pull consumer and
// runs its Fetch loop until ctx is done. Called from Start() in its own
// goroutine, side by side with the existing text/media consumers — see this
// file's own package doc comment above for the placement reasoning.
func (a *Analyzer) runViolationEvidenceBatchConsumer(ctx context.Context) {
	cons, err := a.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name:          violationEvidenceBatchConsumerName,
		Durable:       violationEvidenceBatchConsumerName,
		FilterSubject: models.SubjectViolationEvidenceRecorded,
		AckPolicy:     jetstream.AckExplicitPolicy,
		// AckWait is deliberately its own (longer) knob, not a.cfg.AckWait
		// (the text/media consumers' own) — same reasoning as dispatcher's
		// groupMemberBatchAckWait: a batch holds every one of its messages
		// un-acked for the whole Fetch-then-write cycle.
		AckWait: a.violationEvidenceBatchAckWait,
		// MaxDeliver reuses a.cfg.MaxDeliver — same fleet-wide redelivery
		// ceiling as every other consumer in this codebase; an insert is
		// idempotent enough for this purpose (a redelivered, already-landed
		// document just becomes one more audit-trail row for the same
		// violation, not a correctness problem for a write-only telemetry
		// collection with no uniqueness constraint).
		MaxDeliver: a.cfg.MaxDeliver,
		// MaxAckPending must cover at least one full in-flight Fetch batch —
		// see New()'s own clamp, same reasoning as groupMemberBatchMaxAckPending.
		MaxAckPending: a.violationEvidenceBatchMaxAckPending,
	})
	if err != nil {
		// Best-effort infrastructure for an already-best-effort feature
		// (violation-evidence telemetry) — a registration failure here
		// (e.g. NATS unreachable at startup) must not crash the whole
		// message-analyzer process, which still needs to run its own
		// text/media consumers.
		a.log.Error("violation evidence batch: consumer registration failed, batching disabled for this process lifetime", logger.Error(err))
		return
	}

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		batch, err := cons.Fetch(a.violationEvidenceBatchSize, jetstream.FetchMaxWait(a.violationEvidenceBatchMaxWait))
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			a.log.Warn("violation evidence batch: fetch failed", logger.Error(err))
			continue
		}

		var msgs []jetstream.Msg
		for msg := range batch.Messages() {
			msgs = append(msgs, msg)
		}
		if err := batch.Error(); err != nil {
			a.log.Warn("violation evidence batch: batch delivery reported an error", logger.Error(err), logger.Int("messages_received", len(msgs)))
		}
		if len(msgs) == 0 {
			continue
		}

		a.processViolationEvidenceBatch(ctx, msgs)
	}
}

// processViolationEvidenceBatch unmarshals every message, writes the valid
// ones as one Mongo InsertMany call via SaveViolationEvidenceBatch, and
// Acks/Naks each message individually based on that call's own
// per-document result — never "ack the whole batch or nothing".
func (a *Analyzer) processViolationEvidenceBatch(ctx context.Context, msgs []jetstream.Msg) {
	violationEvidenceBatchSizeObserved.Observe(float64(len(msgs)))

	docs := make([]mongostore.ViolationEvidenceDoc, 0, len(msgs))
	valid := make([]jetstream.Msg, 0, len(msgs))
	for _, msg := range msgs {
		var evt models.ViolationEvidenceRecordedEvent
		if err := json.Unmarshal(msg.Data(), &evt); err != nil {
			// A malformed payload will never succeed no matter how many
			// times JetStream redelivers it — Term it (not Nak).
			a.log.Error("violation evidence batch: unmarshal failed, terminating message", logger.Error(err))
			_ = msg.Term()
			violationEvidenceBatchRowResult.WithLabelValues("malformed").Inc()
			continue
		}
		docs = append(docs, mongostore.ViolationEvidenceDoc{
			GroupID:           evt.GroupID,
			UserID:            evt.UserID,
			ViolationType:     evt.ViolationType,
			Severity:          evt.Severity,
			Detail:            evt.Detail,
			Confidence:        evt.Confidence,
			SourceService:     evt.SourceService,
			RefMessageID:      evt.RefMessageID,
			NormalizerVersion: evt.NormalizerVersion,
		})
		valid = append(valid, msg)
	}
	if len(docs) == 0 {
		return
	}

	if a.mongo == nil {
		// No Mongo configured at all for this process — Nak every message
		// so this is a visible, retried no-op rather than a silent drop
		// (mirrors the "Mongo unreachable" branch below; in production
		// a.mongo is always wired, this only guards misconfigured/partial
		// test setups).
		for _, msg := range valid {
			_ = msg.Nak()
			violationEvidenceBatchRowResult.WithLabelValues("nakked").Inc()
		}
		return
	}

	succeeded, err := a.mongo.SaveViolationEvidenceBatch(ctx, docs)
	if err != nil {
		// Mongo unreachable (or some other whole-call failure): per this
		// task's explicit requirement, every message in this batch Naks —
		// not silently dropped — so JetStream redelivers the whole batch
		// later. NakWithDelay avoids hot-looping Fetch-fail-Nak-Fetch
		// against a Mongo outage that will take more than an instant to
		// recover from.
		a.log.Warn("violation evidence batch: batch write failed, nak-ing whole batch for redelivery",
			logger.Error(err), logger.Int("batch_size", len(valid)))
		violationEvidenceBatchWriteFailures.Inc()
		for _, msg := range valid {
			_ = msg.NakWithDelay(violationEvidenceBatchWriteFailureNakDelay)
			violationEvidenceBatchRowResult.WithLabelValues("nakked").Inc()
		}
		return
	}

	for i, msg := range valid {
		if succeeded[i] {
			_ = msg.Ack()
			violationEvidenceBatchRowResult.WithLabelValues("acked").Inc()
		} else {
			// This one document was rejected server-side (see
			// SaveViolationEvidenceBatch's own doc comment — not expected
			// in production today, no unique index exists on this
			// collection) while every other document in the same call
			// landed — plain Nak (instant redelivery), not delayed.
			_ = msg.Nak()
			violationEvidenceBatchRowResult.WithLabelValues("nakked").Inc()
		}
	}
}

// violationEvidenceBatchWriteFailureNakDelay bounds how long a whole-batch
// Nak (Mongo unreachable) waits before JetStream tries redelivering — see
// its use above. Same value as dispatcher's groupMemberBatchWriteFailureNakDelay.
const violationEvidenceBatchWriteFailureNakDelay = 5 * time.Second
