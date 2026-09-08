package dispatcher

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

// groupmemberbatch.go implements plan 091 phase 3 item 4's cross-message
// batching consumer — the concrete answer to this task's own founding
// request: "instead of sending 10 update requests to the database per
// second, send one batched request, then find out which ones succeeded
// and which didn't". recordGroupMember (routemessage.go) publishes one
// models.GroupMemberSeenEvent per claimed (group, user) sighting instead
// of writing to Postgres inline; this file's consumer pulls up to
// groupMemberBatchSize of those (or waits up to groupMemberBatchMaxWait,
// whichever comes first) and writes them as one Postgres transaction via
// pgstore.UpsertGroupMemberBatchMulti, then Acks/Naks each NATS message
// individually based on that transaction's own per-row result.
//
// Placement: dispatcher itself, as a second, independent JetStream
// consumer registered alongside the existing "dispatcher" raw-update
// consumer in Start() — dispatcher already owns this data path (it is the
// only publisher of SubjectGroupMemberSeen), already holds the
// pgstore/NATS wiring this needs, and message-analyzer already runs two
// independent consumers (text + media) side by side in exactly this
// shape, so this follows an established, not a new, pattern. A separate
// service was considered and rejected: it would need its own copy of the
// pgstore wiring for a single new table's writes, with no other
// responsibility to justify a whole new deployable.
const groupMemberBatchConsumerName = "dispatcher-groupmember-batch"

var (
	groupMemberBatchSizeObserved = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "dispatcher_groupmember_batch_size",
		Help:    "Number of GroupMemberSeenEvent messages collected per batch-write attempt",
		Buckets: []float64{1, 5, 10, 25, 50, 100, 200, 400, 800},
	})
	groupMemberBatchRowResult = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "dispatcher_groupmember_batch_row_result_total",
		Help: "Per-sighting outcome of the group-member batch write",
	}, []string{"result"}) // acked|nakked|malformed
	groupMemberBatchWriteFailures = promauto.NewCounter(prometheus.CounterOpts{
		Name: "dispatcher_groupmember_batch_write_failures_total",
		Help: "Whole-batch Postgres write failures (every message in the batch Nak'd for redelivery)",
	})
)

// runGroupMemberBatchConsumer registers the durable pull consumer and runs
// its Fetch loop until ctx is done. Called from Start() in its own
// goroutine, side by side with the existing raw-update worker pool —
// see this file's own package doc comment above for why dispatcher is the
// right home.
func (d *Dispatcher) runGroupMemberBatchConsumer(ctx context.Context) {
	cons, err := d.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name:          groupMemberBatchConsumerName,
		Durable:       groupMemberBatchConsumerName,
		FilterSubject: models.SubjectGroupMemberSeen,
		AckPolicy:     jetstream.AckExplicitPolicy,
		// AckWait is deliberately its own (longer) knob, not d.cfg.AckWait
		// (the raw-update consumer's): a batch holds every one of its
		// messages un-acked for the whole Fetch-then-write cycle, which can
		// take longer than a single message's own routing — see
		// groupMemberBatchAckWait's doc comment on the Dispatcher struct.
		AckWait: d.groupMemberBatchAckWait,
		// MaxDeliver reuses d.cfg.MaxDeliver — same fleet-wide redelivery
		// ceiling as every other consumer in this codebase; the upserts
		// this batch writes are idempotent, so redelivery after a
		// transient failure is always safe, just occasionally redundant.
		MaxDeliver: d.cfg.MaxDeliver,
		// MaxAckPending must cover at least one full in-flight Fetch batch
		// or JetStream would refuse to hand out the tail of a batch once
		// this many messages are outstanding un-acked, silently shrinking
		// the effective batch size below groupMemberBatchSize — see New()'s
		// own clamp.
		MaxAckPending: d.groupMemberBatchMaxAckPending,
	})
	if err != nil {
		// This consumer is best-effort infrastructure for an
		// already-best-effort feature (group-membership tracking) — a
		// registration failure here (e.g. NATS unreachable at startup)
		// must not crash the whole dispatcher process, which still needs
		// to route real anti-spam traffic via its other consumer.
		d.log.Error("groupmember batch: consumer registration failed, batching disabled for this process lifetime", logger.Error(err))
		return
	}

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		// Fetch itself has no ctx parameter (nats.go v1.34.1's pull-consumer
		// API bounds it purely by FetchMaxWait) — shutdown latency here is
		// bounded by groupMemberBatchMaxWait, checked again at the top of
		// the loop on every iteration.
		batch, err := cons.Fetch(d.groupMemberBatchSize, jetstream.FetchMaxWait(d.groupMemberBatchMaxWait))
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			d.log.Warn("groupmember batch: fetch failed", logger.Error(err))
			continue
		}

		var msgs []jetstream.Msg
		for msg := range batch.Messages() {
			msgs = append(msgs, msg)
		}
		if err := batch.Error(); err != nil {
			// A partial batch (some messages arrived before the error) is
			// still processed below with whatever it collected — msgs
			// already holds them, Messages() is drained above regardless
			// of this error per its own doc comment ("always closed").
			d.log.Warn("groupmember batch: batch delivery reported an error", logger.Error(err), logger.Int("messages_received", len(msgs)))
		}
		if len(msgs) == 0 {
			continue // nothing arrived this window — Fetch's own MaxWait already paced us
		}

		d.processGroupMemberBatch(ctx, msgs)
	}
}

// processGroupMemberBatch unmarshals every message, writes the valid ones
// as one Postgres transaction via UpsertGroupMemberBatchMulti, and
// Acks/Naks each message individually based on the transaction's own
// per-row result — never "ack the whole batch or nothing".
func (d *Dispatcher) processGroupMemberBatch(ctx context.Context, msgs []jetstream.Msg) {
	groupMemberBatchSizeObserved.Observe(float64(len(msgs)))

	sightings := make([]pgstore.GroupMemberSighting, 0, len(msgs))
	valid := make([]jetstream.Msg, 0, len(msgs))
	for _, msg := range msgs {
		var evt models.GroupMemberSeenEvent
		if err := json.Unmarshal(msg.Data(), &evt); err != nil {
			// A malformed payload will never succeed no matter how many
			// times JetStream redelivers it — Term it (not Nak) so it
			// doesn't keep coming back and doesn't waste a redelivery
			// slot MaxDeliver would otherwise eventually exhaust anyway.
			d.log.Error("groupmember batch: unmarshal failed, terminating message", logger.Error(err))
			_ = msg.Term()
			groupMemberBatchRowResult.WithLabelValues("malformed").Inc()
			continue
		}
		sightings = append(sightings, pgstore.GroupMemberSighting{
			GroupID:       evt.GroupID,
			GroupTitle:    evt.GroupTitle,
			GroupUsername: evt.GroupUsername,
			UserID:        evt.UserID,
			Username:      evt.Username,
			FirstName:     evt.FirstName,
			LastName:      evt.LastName,
			IsBot:         evt.IsBot,
		})
		valid = append(valid, msg)
	}
	if len(sightings) == 0 {
		return
	}

	if d.pg == nil {
		// No Postgres configured at all for this process — Nak every
		// message so this is a visible, retried no-op rather than a
		// silent drop (mirrors the "Postgres unreachable" branch below;
		// in production d.pg is always wired, this only guards
		// misconfigured/partial test setups).
		for _, msg := range valid {
			_ = msg.Nak()
			groupMemberBatchRowResult.WithLabelValues("nakked").Inc()
		}
		return
	}

	succeeded, err := d.pg.UpsertGroupMemberBatchMulti(ctx, sightings)
	if err != nil {
		// Postgres unreachable (or some other whole-transaction failure,
		// e.g. Commit itself failing): per this task's explicit
		// requirement, every message in this batch Naks — not silently
		// dropped — so JetStream redelivers the whole batch later.
		// NakWithDelay (not a plain instant Nak) avoids hot-looping
		// Fetch-fail-Nak-Fetch against a Postgres outage that will take
		// more than an instant to recover from.
		d.log.Warn("groupmember batch: batch write failed, nak-ing whole batch for redelivery",
			logger.Error(err), logger.Int("batch_size", len(valid)))
		groupMemberBatchWriteFailures.Inc()
		for _, msg := range valid {
			_ = msg.NakWithDelay(groupMemberBatchWriteFailureNakDelay)
			groupMemberBatchRowResult.WithLabelValues("nakked").Inc()
		}
		return
	}

	for i, msg := range valid {
		if succeeded[i] {
			_ = msg.Ack()
			groupMemberBatchRowResult.WithLabelValues("acked").Inc()
		} else {
			// This one row's own SAVEPOINT rolled back (e.g. lock
			// contention past pgstore.GroupMemberBatchLockTimeout) while
			// every other row in the same transaction committed — plain
			// Nak (instant redelivery), not delayed, since this is
			// expected to often succeed on the very next attempt.
			_ = msg.Nak()
			groupMemberBatchRowResult.WithLabelValues("nakked").Inc()
		}
	}
}

// groupMemberBatchWriteFailureNakDelay bounds how long a whole-batch Nak
// (Postgres unreachable) waits before JetStream tries redelivering — see
// its use above.
const groupMemberBatchWriteFailureNakDelay = 5 * time.Second
