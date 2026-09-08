package dispatcher

import (
	"context"
	"fmt"
	"sync"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go/jetstream"
)

// workerpool.go implements plan 091 Phase 1's bounded worker pool around
// dispatcher.Start()'s single jetstream.Consume callback. Before this
// change, Consume's callback ran d.route(ctx, msg) synchronously, one
// message at a time — nats.go v1.34.1 dispatches a pull consumer's Consume
// callback from exactly one goroutine per subscription (see
// jetstream/pull.go's internalHandler), so throughput was bounded by
// per-message sequential Redis/Postgres/Mongo round trips regardless of how
// many idle CPU cores sat next to it (see plan 091's Context).
//
// The pool itself is deliberately generic over a messageProcessor function
// rather than hardcoding d.route — this is what makes it unit-testable
// without a live JetStream/NATS connection (see workerpool_test.go): tests
// exercise the exact same submit -> N workers -> recover/Ack/Nak -> drain
// -on-shutdown machinery production uses, just with a test double standing
// in for d.route's own external I/O. d.route's signature and body are not
// modified by this file at all — dispatcher.go's Start() simply passes
// d.route as the messageProcessor.

// messageProcessor is the shape of the per-message work a workerPool
// invokes. In production this is exactly d.route (see dispatcher.go's
// Start); tests substitute a lightweight double so the pool's concurrency/
// panic-recovery/shutdown behavior can be verified without any real
// Redis/Postgres/Mongo/NATS dependency.
type messageProcessor func(ctx context.Context, msg jetstream.Msg) error

// workerPool is a small bounded pool of goroutines pulling jetstream.Msg
// values off an internal buffered channel and running each through a
// messageProcessor, Ack()ing or Nak()ing exactly like dispatcher.Start()'s
// single callback did before this plan. At workerCount == 1 — the default,
// see DISPATCHER_WORKER_COUNT in dispatcher.go's Start — this is
// behaviorally identical to the pre-pool shape: one goroutine, one message
// at a time, processed in the exact order Consume delivered them (a single
// reader draining a FIFO channel cannot reorder its input).
type workerPool struct {
	ch     chan jetstream.Msg
	wg     sync.WaitGroup
	log    *logger.Logger
	mu     sync.Mutex // guards closed, and serializes submit() against closeAndWait()'s close(ch) so neither races a send onto a closed channel
	closed bool
}

// newWorkerPool builds a pool whose internal channel has room for
// bufferSize messages. Per plan 091's Target design, this buffer should be
// small (N or 2N workers) so a stalled pool applies backpressure to the
// Consume callback itself (submit blocks) rather than growing an unbounded
// in-process queue on top of whatever JetStream's own MaxAckPending already
// permits in flight.
func newWorkerPool(bufferSize int, log *logger.Logger) *workerPool {
	if bufferSize < 1 {
		bufferSize = 1
	}
	return &workerPool{
		ch:  make(chan jetstream.Msg, bufferSize),
		log: log,
	}
}

// start launches workerCount goroutines, each looping over the pool's
// channel and running every message it receives through process.
func (p *workerPool) start(ctx context.Context, workerCount int, process messageProcessor) {
	if workerCount < 1 {
		workerCount = 1
	}
	p.wg.Add(workerCount)
	for i := 0; i < workerCount; i++ {
		go func() {
			defer p.wg.Done()
			for msg := range p.ch {
				p.handleOne(ctx, msg, process)
			}
		}()
	}
}

// handleOne runs process against msg and Acks/Naks based on the result,
// exactly like today's inline callback did. It also recovers any panic
// from inside process — plan 091's Failure Handling contract: one bad
// message must never kill its worker goroutine (let alone the whole
// process, as an unrecovered panic in the old single callback would have),
// it Nak()s just that message (letting JetStream redeliver it) and the
// worker keeps looping.
func (p *workerPool) handleOne(ctx context.Context, msg jetstream.Msg, process messageProcessor) {
	defer func() {
		if r := recover(); r != nil {
			seq := "unknown"
			if md, err := msg.Metadata(); err == nil && md != nil {
				seq = fmt.Sprintf("%d", md.Sequence.Stream)
			}
			p.log.Error("dispatcher worker panic — recovered, nacking message",
				logger.String("subject", msg.Subject()),
				logger.String("sequence", seq),
				logger.Any("panic", r),
			)
			_ = msg.Nak()
		}
	}()

	if err := process(ctx, msg); err != nil {
		p.log.Warn("dispatcher route failed — retrying raw update", logger.Error(err))
		_ = msg.Nak()
		return
	}
	_ = msg.Ack()
}

// submit hands msg to a worker, blocking if the internal channel is full
// (the intended backpressure mechanism — see plan 091's Target design)
// unless ctx is done first, in which case msg is Nak()'d immediately
// instead of being queued (the pool is shutting down; nothing will pick it
// up). Holding p.mu for the whole call — including while blocked in the
// select — serializes every submit against closeAndWait's close(p.ch), so
// the channel is never sent-on after being closed: once ctx is done,
// closeAndWait's own attempt to acquire p.mu simply waits for whichever
// submit call is in flight to finish (which happens quickly, since ctx
// being done is itself one of that call's own select cases).
func (p *workerPool) submit(ctx context.Context, msg jetstream.Msg) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		_ = msg.Nak()
		return
	}
	select {
	case p.ch <- msg:
	case <-ctx.Done():
		_ = msg.Nak()
	}
}

// closeAndWait stops the pool from accepting new messages (further submit
// calls Nak() instead of enqueueing), closes the internal channel so every
// worker's `range p.ch` loop drains whatever was already buffered and then
// returns, and blocks until every worker goroutine has exited. Per plan
// 091's Failure Handling / graceful shutdown contract, dispatcher.Start()
// calls this after <-ctx.Done() and before returning, so cc.Stop() (deferred
// in Start) only runs once every in-flight message has been Ack()'d/Nak()'d
// — no dropped acks on shutdown.
func (p *workerPool) closeAndWait() {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.ch)
	}
	p.mu.Unlock()
	p.wg.Wait()
}
