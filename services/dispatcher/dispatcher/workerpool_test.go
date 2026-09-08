package dispatcher

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// workerpool_test.go covers plan 091 Phase 1: the bounded worker pool
// wrapped around dispatcher.Start()'s single Consume callback. Per the
// plan's own "Existing tests" finding, no test in this package previously
// called the live route()/routeMessage() entry points at all — every test
// here is net-new coverage, not a migration away from an existing
// single-threaded assumption.
//
// fakeJSMsg implements jetstream.Msg (an interface as of the pinned
// nats.go v1.34.1 — see jetstream/message.go) so these tests never need a
// live NATS/JetStream connection, matching how dryrun_test.go/
// publishpolicyordelete_test.go already avoid live NATS/Postgres
// dependencies in this same package.

type fakeJSMsg struct {
	mu      sync.Mutex
	subject string
	data    []byte
	seq     uint64
	acked   bool
	nakked  int
}

func newFakeJSMsg(subject string, data []byte, seq uint64) *fakeJSMsg {
	return &fakeJSMsg{subject: subject, data: data, seq: seq}
}

func (m *fakeJSMsg) Metadata() (*jetstream.MsgMetadata, error) {
	return &jetstream.MsgMetadata{Sequence: jetstream.SequencePair{Stream: m.seq, Consumer: m.seq}}, nil
}
func (m *fakeJSMsg) Data() []byte                     { return m.data }
func (m *fakeJSMsg) Headers() nats.Header             { return nil }
func (m *fakeJSMsg) Subject() string                  { return m.subject }
func (m *fakeJSMsg) Reply() string                    { return "" }
func (m *fakeJSMsg) DoubleAck(context.Context) error  { return m.Ack() }
func (m *fakeJSMsg) NakWithDelay(time.Duration) error { return m.Nak() }
func (m *fakeJSMsg) InProgress() error                { return nil }
func (m *fakeJSMsg) Term() error                      { return nil }
func (m *fakeJSMsg) TermWithReason(string) error      { return nil }

func (m *fakeJSMsg) Ack() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.acked = true
	return nil
}

func (m *fakeJSMsg) Nak() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nakked++
	return nil
}

func (m *fakeJSMsg) isAcked() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.acked
}

func (m *fakeJSMsg) nakCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nakked
}

var _ jetstream.Msg = (*fakeJSMsg)(nil)

// TestWorkerPool_N1_ProcessesOneAtATimeInOrder proves property (1): at the
// default DISPATCHER_WORKER_COUNT=1, a batch of messages is still processed
// strictly one at a time, in submission order — i.e. behaviorally identical
// to the pre-pool direct-callback shape. This exercises the pool wired to
// the real, unmodified d.route (not a test double): every field d.route
// touches before returning (d.redis, and everything routeMessage/routeXxx
// would touch) is nil, and an empty rawTelegramUpdate JSON body (`{}`)
// makes route()'s own switch match no case, so it returns nil — a genuine,
// unmodified call into production code that stays within this package's
// existing nil-guard conventions (see dryrun_test.go's noopLogDispatcher).
func TestWorkerPool_N1_ProcessesOneAtATimeInOrder(t *testing.T) {
	d := noopLogDispatcher() // redis/pg/settings/pub all nil, log is a no-op

	const workerCount = 1
	pool := newWorkerPool(workerCount*2, d.log)

	var (
		mu    sync.Mutex
		order []uint64
		// concurrent marks true if two calls into process ever overlap in
		// time — impossible at workerCount=1 with a single reader.
		inFlight   int32
		concurrent bool
	)
	process := func(ctx context.Context, msg jetstream.Msg) error {
		if atomic.AddInt32(&inFlight, 1) > 1 {
			mu.Lock()
			concurrent = true
			mu.Unlock()
		}
		defer atomic.AddInt32(&inFlight, -1)
		err := d.route(ctx, msg)
		md, _ := msg.Metadata()
		mu.Lock()
		order = append(order, md.Sequence.Stream)
		mu.Unlock()
		// give another goroutine a chance to race in, if the pool allowed it
		time.Sleep(time.Millisecond)
		return err
	}

	pool.start(context.Background(), workerCount, process)

	const n = 20
	msgs := make([]*fakeJSMsg, n)
	for i := 0; i < n; i++ {
		msgs[i] = newFakeJSMsg("telegram.updates.raw.mybot", []byte("{}"), uint64(i+1))
		pool.submit(context.Background(), msgs[i])
	}
	pool.closeAndWait()

	mu.Lock()
	defer mu.Unlock()
	if concurrent {
		t.Fatalf("workerCount=1 pool ran two messages concurrently — must be strictly sequential")
	}
	if len(order) != n {
		t.Fatalf("processed %d messages, want %d", len(order), n)
	}
	for i, seq := range order {
		if seq != uint64(i+1) {
			t.Fatalf("order[%d] = seq %d, want %d (submission order must be preserved at N=1)", i, seq, i+1)
		}
	}
	for i, m := range msgs {
		if !m.isAcked() {
			t.Errorf("message %d: not acked (route returned nil on an empty update, should Ack)", i)
		}
		if m.nakCount() != 0 {
			t.Errorf("message %d: nakked %d times, want 0", i, m.nakCount())
		}
	}
}

// TestWorkerPool_ConcurrentWorkers_NoDataRace proves property (2): with
// workerCount > 1, a batch of independent messages is processed
// concurrently (not serialized down to one-at-a-time) and without
// corrupting shared state. Run with `go test -race` — the shared counter
// below is only ever touched via atomic ops, so a passing -race run plus
// the exact-count assertion together prove the pool doesn't lose or
// double-process messages under real concurrency.
func TestWorkerPool_ConcurrentWorkers_NoDataRace(t *testing.T) {
	const workerCount = 8
	pool := newWorkerPool(workerCount*2, logger.Nop())

	var (
		processed   int64
		maxInFlight int64
		inFlight    int64
	)
	release := make(chan struct{})
	process := func(ctx context.Context, msg jetstream.Msg) error {
		cur := atomic.AddInt64(&inFlight, 1)
		for {
			prev := atomic.LoadInt64(&maxInFlight)
			if cur <= prev || atomic.CompareAndSwapInt64(&maxInFlight, prev, cur) {
				break
			}
		}
		<-release // hold every worker open simultaneously so overlap is observable
		atomic.AddInt64(&inFlight, -1)
		atomic.AddInt64(&processed, 1)
		return nil
	}
	pool.start(context.Background(), workerCount, process)

	const n = 8
	msgs := make([]*fakeJSMsg, n)
	for i := 0; i < n; i++ {
		msgs[i] = newFakeJSMsg("telegram.updates.raw.mybot", []byte("{}"), uint64(i+1))
		pool.submit(context.Background(), msgs[i])
	}

	// Wait until all n workers are simultaneously blocked in process (proves
	// real concurrency, not accidental serialization), then release them.
	deadline := time.After(2 * time.Second)
	for {
		if atomic.LoadInt64(&maxInFlight) == n {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %d concurrent workers; maxInFlight=%d", n, atomic.LoadInt64(&maxInFlight))
		default:
			time.Sleep(time.Millisecond)
		}
	}
	close(release)
	pool.closeAndWait()

	if got := atomic.LoadInt64(&processed); got != n {
		t.Fatalf("processed = %d, want %d", got, n)
	}
	if got := atomic.LoadInt64(&maxInFlight); got != n {
		t.Fatalf("maxInFlight = %d, want %d (all workers should have run concurrently)", got, n)
	}
	for i, m := range msgs {
		if !m.isAcked() {
			t.Errorf("message %d: not acked", i)
		}
	}
}

// TestWorkerPool_PanicRecovered_NaksMessageAndWorkerSurvives proves
// property (3): a panic inside one worker's process call is recovered,
// that specific message is Nak()'d, and the worker goroutine keeps
// processing subsequent messages rather than dying (which — with N
// workers — would otherwise silently shrink the pool one panic at a time).
func TestWorkerPool_PanicRecovered_NaksMessageAndWorkerSurvives(t *testing.T) {
	const workerCount = 1 // pin to one worker so "the same goroutine" survival is unambiguous
	pool := newWorkerPool(workerCount*2, logger.Nop())

	var processedOK int64
	process := func(ctx context.Context, msg jetstream.Msg) error {
		if string(msg.Data()) == "boom" {
			panic("simulated route() panic")
		}
		atomic.AddInt64(&processedOK, 1)
		return nil
	}
	pool.start(context.Background(), workerCount, process)

	before := newFakeJSMsg("s", []byte("ok"), 1)
	boom := newFakeJSMsg("s", []byte("boom"), 2)
	after := newFakeJSMsg("s", []byte("ok"), 3)

	pool.submit(context.Background(), before)
	pool.submit(context.Background(), boom)
	pool.submit(context.Background(), after)
	pool.closeAndWait()

	if !before.isAcked() {
		t.Errorf("before: expected Ack")
	}
	if boom.nakCount() != 1 {
		t.Errorf("boom: nakCount = %d, want 1 (panic must be recovered and Nak()'d)", boom.nakCount())
	}
	if boom.isAcked() {
		t.Errorf("boom: must not be Ack()'d")
	}
	if !after.isAcked() {
		t.Errorf("after: expected Ack — the worker goroutine must keep processing after a panic, not die")
	}
	if got := atomic.LoadInt64(&processedOK); got != 2 {
		t.Errorf("processedOK = %d, want 2 (before + after; boom panicked before incrementing)", got)
	}
}

// TestWorkerPool_ErrorFromProcess_Naks mirrors today's pre-pool contract:
// a non-nil error from process (route()'s existing error-return path, e.g.
// a transient Redis failure) results in Nak(), not Ack() — same as the old
// inline `if err := d.route(...); err != nil { msg.Nak() }`.
func TestWorkerPool_ErrorFromProcess_Naks(t *testing.T) {
	pool := newWorkerPool(2, logger.Nop())
	process := func(ctx context.Context, msg jetstream.Msg) error {
		return errors.New("transient failure")
	}
	pool.start(context.Background(), 1, process)

	m := newFakeJSMsg("s", []byte("{}"), 1)
	pool.submit(context.Background(), m)
	pool.closeAndWait()

	if m.isAcked() {
		t.Errorf("expected no Ack on error")
	}
	if m.nakCount() != 1 {
		t.Errorf("nakCount = %d, want 1", m.nakCount())
	}
}

// TestWorkerPool_GracefulShutdown_DrainsInFlightWork proves property (4):
// cancelling the context and calling closeAndWait lets every message
// already submitted to the pool finish (Ack/Nak) before closeAndWait
// returns — mirroring dispatcher.Start()'s own shutdown sequence
// (<-ctx.Done(); pool.closeAndWait(); return nil — deferred cc.Stop() only
// runs after that). No submitted message may be left unacked/unnaked.
func TestWorkerPool_GracefulShutdown_DrainsInFlightWork(t *testing.T) {
	const workerCount = 4
	pool := newWorkerPool(workerCount*2, logger.Nop())

	started := make(chan struct{}, workerCount)
	unblock := make(chan struct{})
	process := func(ctx context.Context, msg jetstream.Msg) error {
		started <- struct{}{}
		<-unblock // simulate slow in-flight work still running at shutdown time
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	pool.start(ctx, workerCount, process)

	const n = workerCount
	msgs := make([]*fakeJSMsg, n)
	for i := 0; i < n; i++ {
		msgs[i] = newFakeJSMsg("s", []byte("{}"), uint64(i+1))
		pool.submit(ctx, msgs[i])
	}
	// wait until all n are actually in-flight inside process
	for i := 0; i < n; i++ {
		<-started
	}

	// Now simulate dispatcher.Start()'s shutdown: cancel ctx, then run
	// closeAndWait concurrently with the in-flight work finishing (letting
	// the in-flight work complete a moment later, like real I/O would).
	cancel()
	done := make(chan struct{})
	go func() {
		pool.closeAndWait()
		close(done)
	}()

	select {
	case <-done:
		t.Fatalf("closeAndWait returned before in-flight work finished — dropped-ack risk")
	case <-time.After(50 * time.Millisecond):
		// still blocked waiting on in-flight work, as expected
	}

	close(unblock) // let the n in-flight calls finish

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("closeAndWait did not return after in-flight work finished")
	}

	for i, m := range msgs {
		if !m.isAcked() {
			t.Errorf("message %d: not acked after graceful shutdown drained in-flight work", i)
		}
	}
}

// TestWorkerPool_SubmitAfterClose_NaksInsteadOfPanicking guards the
// send-on-closed-channel race this pool's mutex-guarded submit/closeAndWait
// design exists to prevent: once closeAndWait has run, a late submit call
// (e.g. a Consume callback invocation racing shutdown) must Nak() the
// message rather than panicking on a closed channel.
func TestWorkerPool_SubmitAfterClose_NaksInsteadOfPanicking(t *testing.T) {
	pool := newWorkerPool(2, logger.Nop())
	pool.start(context.Background(), 1, func(ctx context.Context, msg jetstream.Msg) error { return nil })
	pool.closeAndWait()

	m := newFakeJSMsg("s", []byte("{}"), 1)
	pool.submit(context.Background(), m) // must not panic
	if m.nakCount() != 1 {
		t.Errorf("nakCount = %d, want 1 (submit after close must Nak, not enqueue)", m.nakCount())
	}
}
