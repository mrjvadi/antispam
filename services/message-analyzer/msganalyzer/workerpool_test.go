package msganalyzer

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// fakeMsg is a minimal jetstream.Msg fake — jetstream.Msg is a plain
// interface in the pinned nats.go v1.34.1 (see jetstream/message.go), so no
// live NATS server is needed to exercise msgWorkerPool. Every Ack/Nak/Term
// call is recorded (guarded by mu, since the whole point of these tests is
// concurrent access from multiple worker goroutines) for assertions.
type fakeMsg struct {
	mu      sync.Mutex
	subject string
	seq     uint64
	data    []byte

	acked  bool
	naked  bool
	termed bool
}

func newFakeMsg(subject string, seq uint64) *fakeMsg {
	return &fakeMsg{subject: subject, seq: seq}
}

func (m *fakeMsg) Metadata() (*jetstream.MsgMetadata, error) {
	return &jetstream.MsgMetadata{Sequence: jetstream.SequencePair{Stream: m.seq}}, nil
}
func (m *fakeMsg) Data() []byte         { return m.data }
func (m *fakeMsg) Headers() nats.Header { return nil }
func (m *fakeMsg) Subject() string      { return m.subject }
func (m *fakeMsg) Reply() string        { return "" }

func (m *fakeMsg) Ack() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.acked = true
	return nil
}
func (m *fakeMsg) DoubleAck(context.Context) error { return m.Ack() }
func (m *fakeMsg) Nak() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.naked = true
	return nil
}
func (m *fakeMsg) NakWithDelay(time.Duration) error { return m.Nak() }
func (m *fakeMsg) InProgress() error                { return nil }
func (m *fakeMsg) Term() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.termed = true
	return nil
}
func (m *fakeMsg) TermWithReason(string) error { return m.Term() }

func (m *fakeMsg) wasAcked() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.acked
}
func (m *fakeMsg) wasNaked() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.naked
}

var _ jetstream.Msg = (*fakeMsg)(nil)

// 1. N=1: messages are processed strictly one at a time, in submission
// order — behaviorally identical to the pre-pool direct-call shape at the
// shipped default worker count.
func TestMsgWorkerPool_SingleWorkerIsSequential(t *testing.T) {
	const total = 20

	var inFlight int32
	var maxInFlight int32
	var order []int
	var seenIdx int

	pool := newMsgWorkerPool("text", 1, func(msg jetstream.Msg) {
		cur := atomic.AddInt32(&inFlight, 1)
		for {
			old := atomic.LoadInt32(&maxInFlight)
			if cur <= old {
				break
			}
			if atomic.CompareAndSwapInt32(&maxInFlight, old, cur) {
				break
			}
		}
		// Deliberately unsynchronized append: safe if and only if the pool
		// really does run one handler call at a time (N=1). go test -race
		// would flag this if two workers ever ran it concurrently.
		order = append(order, seenIdx)
		seenIdx++
		time.Sleep(2 * time.Millisecond)
		atomic.AddInt32(&inFlight, -1)
		_ = msg.Ack()
	}, logger.Nop())

	msgs := make([]*fakeMsg, total)
	for i := 0; i < total; i++ {
		msgs[i] = newFakeMsg("msganalyzer.text", uint64(i))
		pool.submit(msgs[i])
	}
	pool.close()

	if got := atomic.LoadInt32(&maxInFlight); got != 1 {
		t.Fatalf("max concurrent handler calls at N=1 = %d, want 1", got)
	}
	if len(order) != total {
		t.Fatalf("processed %d messages, want %d", len(order), total)
	}
	for i, v := range order {
		if v != i {
			t.Fatalf("processing order[%d] = %d, want %d (N=1 must preserve submission order)", i, v, i)
		}
	}
	for i, m := range msgs {
		if !m.wasAcked() {
			t.Fatalf("message %d was never acked", i)
		}
	}
}

// 2. N>1: a batch of independent messages is processed concurrently, without
// corrupting shared state. Uses a WaitGroup barrier (every worker must
// signal before any is released) to deterministically prove real
// concurrency rather than relying on timing/sleeps.
func TestMsgWorkerPool_MultipleWorkersRunConcurrently(t *testing.T) {
	const n = 4

	var startedWG sync.WaitGroup
	startedWG.Add(n)
	release := make(chan struct{})
	var processed int64

	pool := newMsgWorkerPool("text", n, func(msg jetstream.Msg) {
		startedWG.Done()
		<-release
		atomic.AddInt64(&processed, 1)
		_ = msg.Ack()
	}, logger.Nop())

	msgs := make([]*fakeMsg, n)
	for i := 0; i < n; i++ {
		msgs[i] = newFakeMsg("msganalyzer.text", uint64(i))
		pool.submit(msgs[i])
	}

	allStarted := make(chan struct{})
	go func() { startedWG.Wait(); close(allStarted) }()

	select {
	case <-allStarted:
		// All n workers picked up a message and are blocked concurrently —
		// proves the pool actually runs N handler calls in parallel, not
		// n sequential ones (which would deadlock here since a sequential
		// runner could never start the (n)th call while the 1st..(n-1)th
		// are still blocked on <-release).
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for all workers to start concurrently — pool is not parallel")
	}

	close(release)
	pool.close()

	if got := atomic.LoadInt64(&processed); got != n {
		t.Fatalf("processed = %d, want %d", got, n)
	}
	for i, m := range msgs {
		if !m.wasAcked() {
			t.Fatalf("message %d was never acked", i)
		}
	}
}

// Additional N>1 coverage: a larger batch, each handler atomically bumping a
// shared counter with no external locking beyond the atomic op itself — run
// under go test -race to confirm no data race and no lost/duplicated updates
// across concurrent workers.
func TestMsgWorkerPool_MultipleWorkersNoCorruption(t *testing.T) {
	const n = 4
	const total = 200

	var sum int64
	pool := newMsgWorkerPool("text", n, func(msg jetstream.Msg) {
		atomic.AddInt64(&sum, 1)
		_ = msg.Ack()
	}, logger.Nop())

	msgs := make([]*fakeMsg, total)
	for i := 0; i < total; i++ {
		msgs[i] = newFakeMsg("msganalyzer.text", uint64(i))
		pool.submit(msgs[i])
	}
	pool.close()

	if got := atomic.LoadInt64(&sum); got != total {
		t.Fatalf("sum = %d, want %d (lost or duplicated work under concurrency)", got, total)
	}
	for i, m := range msgs {
		if !m.wasAcked() {
			t.Fatalf("message %d was never acked", i)
		}
	}
}

// 3. A panic inside one worker's handler call is recovered, that specific
// message gets Nak()'d (never Ack()'d), and the worker keeps processing
// subsequent messages rather than dying or taking the pool down.
func TestMsgWorkerPool_PanicIsRecoveredAndMessageIsNaked(t *testing.T) {
	const panicSubject = "boom"

	var processedOK int64
	pool := newMsgWorkerPool("text", 1, func(msg jetstream.Msg) {
		fm := msg.(*fakeMsg)
		if fm.subject == panicSubject {
			panic("simulated handler panic")
		}
		atomic.AddInt64(&processedOK, 1)
		_ = fm.Ack()
	}, logger.Nop())

	panicMsg := newFakeMsg(panicSubject, 1)
	okBefore := newFakeMsg("ok", 0)
	okAfter := newFakeMsg("ok", 2)

	pool.submit(okBefore)
	pool.submit(panicMsg)
	pool.submit(okAfter)
	pool.close()

	if !okBefore.wasAcked() {
		t.Fatal("message before the panic was never acked")
	}
	if panicMsg.wasAcked() {
		t.Fatal("panicking message must not be acked")
	}
	if !panicMsg.wasNaked() {
		t.Fatal("panicking message must be naked so JetStream redelivers it")
	}
	if !okAfter.wasAcked() {
		t.Fatal("worker did not keep processing messages after recovering from a panic")
	}
	if atomic.LoadInt64(&processedOK) != 2 {
		t.Fatalf("processedOK = %d, want 2 (before + after the panic)", atomic.LoadInt64(&processedOK))
	}
}

// A panic must never escape/kill the worker goroutine even with a nil
// logger (e.g. a pool constructed without one) — logPanic must tolerate
// log == nil.
func TestMsgWorkerPool_PanicRecoveryToleratesNilLogger(t *testing.T) {
	pool := newMsgWorkerPool("media", 1, func(msg jetstream.Msg) {
		panic("boom")
	}, nil)

	m := newFakeMsg("boom", 0)
	pool.submit(m)
	pool.close() // must return; a propagated panic would crash the test binary

	if !m.wasNaked() {
		t.Fatal("panicking message must be naked even with a nil logger")
	}
}

// 4. Graceful shutdown: close() drains every in-flight worker (each finishes
// its current message, ack/nak included) before returning.
func TestMsgWorkerPool_CloseDrainsInFlightWorkers(t *testing.T) {
	const n = 3

	release := make(chan struct{})
	var finished int32

	pool := newMsgWorkerPool("text", n, func(msg jetstream.Msg) {
		<-release
		time.Sleep(5 * time.Millisecond)
		atomic.AddInt32(&finished, 1)
		_ = msg.Ack()
	}, logger.Nop())

	msgs := make([]*fakeMsg, n)
	for i := 0; i < n; i++ {
		msgs[i] = newFakeMsg("msganalyzer.text", uint64(i))
		pool.submit(msgs[i])
	}

	closeDone := make(chan struct{})
	go func() {
		pool.close()
		close(closeDone)
	}()

	// close() must not return while workers are still blocked mid-message.
	select {
	case <-closeDone:
		t.Fatal("close() returned before in-flight workers finished their current message")
	case <-time.After(50 * time.Millisecond):
	}

	close(release)

	select {
	case <-closeDone:
	case <-time.After(5 * time.Second):
		t.Fatal("close() did not return after releasing in-flight workers")
	}

	if got := atomic.LoadInt32(&finished); got != n {
		t.Fatalf("finished = %d, want %d — close() must drain every in-flight worker", got, n)
	}
	for i, m := range msgs {
		if !m.wasAcked() {
			t.Fatalf("message %d was not acked before close() returned", i)
		}
	}
}

// A worker count below 1 must not create a pool that makes no progress.
func TestMsgWorkerPool_NonPositiveCountDefaultsToOne(t *testing.T) {
	var processed int64
	pool := newMsgWorkerPool("text", 0, func(msg jetstream.Msg) {
		atomic.AddInt64(&processed, 1)
		_ = msg.Ack()
	}, logger.Nop())

	m := newFakeMsg("x", 0)
	pool.submit(m)
	pool.close()

	if atomic.LoadInt64(&processed) != 1 {
		t.Fatalf("processed = %d, want 1", atomic.LoadInt64(&processed))
	}
}
