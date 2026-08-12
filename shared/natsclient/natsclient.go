package natsclient

import (
	"context"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// Connect returns a NATS connection with auto-reconnect.
func Connect(url, serviceName string, log *logger.Logger) (*nats.Conn, error) {
	nc, err := nats.Connect(url,
		nats.Name(serviceName),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2*time.Second),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			log.Warn("nats disconnected", logger.Error(err))
		}),
		nats.ReconnectHandler(func(_ *nats.Conn) {
			log.Info("nats reconnected")
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("nats connect: %w", err)
	}
	return nc, nil
}

// MaxMsgSize is the hard ceiling JetStream enforces on any single message
// published to the TELEGRAM stream — exported so every publish-side caller
// (gateway's webhook/poller body caps, shared/publisher's preflight) can
// stay coordinated with the one value NATS itself actually enforces,
// instead of each guessing its own independent cap (plan 012 §12 Phase B
// item 3 — "coordinate the body cap with NATS MaxMsgSize via a shared
// config validator").
const MaxMsgSize = 1024 * 1024

// MaxRawUpdatePayloadBytes is the cap gateway/poller apply to one raw
// Telegram update's JSON body before publishing it. Set below MaxMsgSize
// (not equal to it) to leave headroom for NATS message framing and the
// trace-context headers publisher.traceHeaders attaches to every publish —
// a payload sized exactly at MaxMsgSize would still be rejected once framing
// overhead is added, which is the exact kind of mismatch this constant
// exists to prevent.
const MaxRawUpdatePayloadBytes = MaxMsgSize - 64*1024

// BootstrapStream ensures the single TELEGRAM stream exists with all subjects.
// Idempotent — safe to call from every service on startup.
func BootstrapStream(ctx context.Context, nc *nats.Conn) (jetstream.JetStream, error) {
	js, err := jetstream.New(nc)
	if err != nil {
		return nil, fmt.Errorf("jetstream: %w", err)
	}

	_, err = js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name: models.StreamName,
		Subjects: []string{
			models.SubjectRaw,
			"events.>",
			"stream.>",
			"action.queue.>",
			"v1.>",
		},
		// InterestPolicy (not WorkQueuePolicy): multiple services need their
		// own independent durable consumer on the same subject (e.g. both
		// events-manager and sybil-detection consume events.chat.action) —
		// WorkQueuePolicy requires non-overlapping filter subjects across
		// every consumer stream-wide and rejects this with "filtered
		// consumer not unique on workqueue stream". InterestPolicy still
		// auto-removes a message once every interested durable has acked it.
		Retention:  jetstream.InterestPolicy,
		MaxAge:     24 * time.Hour,
		Storage:    jetstream.FileStorage,
		Replicas:   1,
		Discard:    jetstream.DiscardOld,
		MaxMsgs:    10_000_000,
		MaxMsgSize: MaxMsgSize,
	})
	if err != nil {
		return nil, fmt.Errorf("ensure stream: %w", err)
	}

	return js, nil
}
