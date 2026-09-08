package msganalyzer

import (
	"sync"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go/jetstream"
)

// msgWorkerPool is the bounded per-Consume()-callback worker pool from plan
// 091 ("Dispatcher + Message-Analyzer Consumer Parallelization"), Phase 2.
//
// Background: nats.go v1.34.1's pull-consumer Consume wires the supplied
// jetstream.MessageHandler onto one dedicated per-subscription goroutine
// that invokes it synchronously, one message at a time — MaxAckPending/
// AckWait bound how many messages the *server* lets sit unacked, they grant
// no handler concurrency at all. msgWorkerPool adds that concurrency purely
// around the existing handler: N goroutines pull jetstream.Msg values off a
// small buffered channel and run the exact same handler body that used to
// run directly inside the Consume callback. At N=1 (the shipped default for
// both text and media pools) this is behaviorally identical to today: one
// goroutine, one message at a time, same ordering.
//
// Ordering/acking/backpressure/shutdown all follow the plan's Target design
// and Failure Handling sections:
//   - No ordering guarantee is required (every stateful primitive on these
//     hot paths is already idempotent/order-independent — see the plan).
//   - handler itself decides Ack/Nak/Term for the jetstream.Msg it holds,
//     exactly as it does today; the pool never acks/naks on the happy path.
//   - The channel is a small fixed buffer (2N) so a stalled pool applies
//     backpressure to submit (blocking) rather than growing an unbounded
//     in-process queue.
//   - A panic inside handler is recovered here (never propagated — a bare
//     unrecovered panic in today's single callback already crashes the
//     process; a pool of N goroutines must not become N independent, harder-
//     to-notice crash points), logged with the offending message's subject
//     and stream sequence, and only that one message is Nak()'d — the
//     worker goroutine keeps running afterward.
//   - close() stops accepting new work and blocks until every worker has
//     finished the message it was already holding, so Start() never returns
//     (and cc.Stop() never fully unwinds) with a message silently dropped
//     mid-flight.
type msgWorkerPool struct {
	name    string // "text" / "media" — panic-log / diagnostic context only
	handler func(msg jetstream.Msg)
	log     *logger.Logger

	ch chan jetstream.Msg
	wg sync.WaitGroup
}

// newMsgWorkerPool starts n worker goroutines (n<1 is treated as 1 — the
// pool must always make forward progress) reading off a buffered channel of
// size 2n and returns the pool ready to accept submit() calls. handler is
// run unmodified for every message — callers must not change its signature
// or body; only the concurrency/dispatch around it is new.
func newMsgWorkerPool(name string, n int, handler func(msg jetstream.Msg), log *logger.Logger) *msgWorkerPool {
	if n < 1 {
		n = 1
	}
	p := &msgWorkerPool{
		name:    name,
		handler: handler,
		log:     log,
		ch:      make(chan jetstream.Msg, 2*n),
	}
	p.wg.Add(n)
	for i := 0; i < n; i++ {
		go p.loop()
	}
	return p
}

// loop is one worker goroutine's body: pull a message, run it (with panic
// recovery), repeat until the channel is closed and drained.
func (p *msgWorkerPool) loop() {
	defer p.wg.Done()
	for msg := range p.ch {
		p.runOne(msg)
	}
}

// runOne invokes handler for msg, recovering any panic so it can never take
// down the worker goroutine (or, transitively, the process). On a recovered
// panic the message is Nak()'d — letting JetStream redeliver it — exactly
// the same outcome the pre-pool code got from an unhandled error return, per
// plan 091's Failure Handling section.
func (p *msgWorkerPool) runOne(msg jetstream.Msg) {
	defer func() {
		if r := recover(); r != nil {
			p.logPanic(msg, r)
			_ = msg.Nak()
		}
	}()
	p.handler(msg)
}

func (p *msgWorkerPool) logPanic(msg jetstream.Msg, r any) {
	if p.log == nil {
		return
	}
	fields := []logger.Field{
		logger.String("pool", p.name),
		logger.String("subject", msg.Subject()),
		logger.Any("panic", r),
	}
	if meta, err := msg.Metadata(); err == nil && meta != nil {
		fields = append(fields, logger.Any("stream_seq", meta.Sequence.Stream))
	}
	p.log.Error("panic recovered in message-analyzer worker pool — message nak'd", fields...)
}

// submit hands msg to the pool, blocking if every worker is already busy and
// the buffer is full — this is the pool's deliberate backpressure mechanism
// (see plan 091's Target design). Must not be called after close().
func (p *msgWorkerPool) submit(msg jetstream.Msg) {
	p.ch <- msg
}

// close stops accepting new work and blocks until every in-flight worker has
// finished (acked/nak'd) the message it was holding. Safe to call exactly
// once per pool.
func (p *msgWorkerPool) close() {
	close(p.ch)
	p.wg.Wait()
}
