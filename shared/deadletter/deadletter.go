// Package deadletter gives every NATS consumer a consistent way to handle a
// message that is about to exhaust its consumer's MaxDeliver attempts:
// instead of letting JetStream silently drop it after the last failed Nak
// (prog.md §20's "dead-letter handling" requirement, and §33's "failed
// events that exceed retry limits must move to a dead-letter flow with
// sufficient context for investigation or replay"), it's persisted to
// Postgres first, then explicitly terminated.
package deadletter

import (
	"context"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

type Store struct {
	pg  *pgstore.Store
	log *logger.Logger
}

func New(pg *pgstore.Store, log *logger.Logger) *Store {
	return &Store{pg: pg, log: log}
}

// ShouldDeadLetter reports whether msg is on its final delivery attempt for
// the given consumer's MaxDeliver — the caller should Record and Term
// instead of Nak'ing again (a further Nak would just let JetStream drop it
// silently once MaxDeliver is exhausted).
func ShouldDeadLetter(msg jetstream.Msg, maxDeliver int) bool {
	meta, err := msg.Metadata()
	if err != nil {
		return false
	}
	return int(meta.NumDelivered) >= maxDeliver
}

// Record best-effort persists a message for later investigation/replay — a
// Postgres write failure here is logged, never propagated, since dead-letter
// recording must not itself become a new source of message loss. A nil
// Store (e.g. in tests that don't wire Postgres) is a no-op.
func (s *Store) Record(ctx context.Context, subject string, payload []byte, cause error) {
	if s == nil {
		return
	}
	lastErr := ""
	if cause != nil {
		lastErr = cause.Error()
	}
	if err := s.pg.InsertDeadLetter(ctx, subject, payload, lastErr); err != nil {
		s.log.Warn("deadletter: insert failed", logger.String("subject", subject), logger.Error(err))
	}
}

// HandleNak is the single call site every consumer's failure path should use
// instead of msg.Nak()/msg.NakWithDelay(delay): on the final delivery
// attempt it records the dead letter and terminates the message; otherwise
// it performs the requested Nak so JetStream redelivers as usual. delay <= 0
// means an immediate Nak. A nil Store still applies the Nak/Term decision,
// it just skips the Postgres recording.
func (s *Store) HandleNak(ctx context.Context, msg jetstream.Msg, maxDeliver int, delay time.Duration, subject string, cause error) {
	if ShouldDeadLetter(msg, maxDeliver) {
		s.Record(ctx, subject, msg.Data(), cause)
		_ = msg.Term()
		return
	}
	if delay > 0 {
		_ = msg.NakWithDelay(delay)
	} else {
		_ = msg.Nak()
	}
}
