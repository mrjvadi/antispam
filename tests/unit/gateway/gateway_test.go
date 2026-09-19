package gateway_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/services/gateway/gateway"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// ── Mock publisher ─────────────────────────────────────────────────────────────

type mockPub struct {
	mu       sync.Mutex
	calls    [][]byte
	failNext bool
	delay    time.Duration
}

func (m *mockPub) PublishRaw(_ context.Context, _ string, body []byte) error {
	if m.delay > 0 {
		time.Sleep(m.delay)
	}
	if m.failNext {
		m.failNext = false
		return fmt.Errorf("nats: stream not found")
	}
	m.mu.Lock()
	m.calls = append(m.calls, body)
	m.mu.Unlock()
	return nil
}

func (m *mockPub) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

// ── Helpers ────────────────────────────────────────────────────────────────────

func newGW(t *testing.T, workers, queue int, pub gateway.RawPublisher) *gateway.Gateway {
	t.Helper()
	return gateway.NewWithPool(pub, workers, queue, "test-secret", "8080", logger.Nop())
}

func startPool(t *testing.T, gw *gateway.Gateway) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	go gw.StartPool(ctx)
	time.Sleep(10 * time.Millisecond) // let workers spin up
	return cancel
}

func post(body, token string) *http.Request {
	r := httptest.NewRequest("POST", "/webhook", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("X-Telegram-Bot-Api-Secret-Token", token)
	}
	return r
}

// ── Tests ──────────────────────────────────────────────────────────────────────

func TestWebhook_OK(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)
	cancel := startPool(t, gw)
	defer cancel()

	w := httptest.NewRecorder()
	gw.HandleWebhook(w, post(`{"update_id":1,"message":{}}`, "test-secret"))

	if w.Code != http.StatusOK {
		t.Errorf("status: got %d, want 200", w.Code)
	}
	if pub.count() != 1 {
		t.Errorf("publish count: got %d, want 1", pub.count())
	}
}

func TestWebhook_WrongToken_Returns403(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)

	w := httptest.NewRecorder()
	gw.HandleWebhook(w, post(`{"update_id":1,"message":{}}`, "WRONG"))

	if w.Code != http.StatusForbidden {
		t.Errorf("got %d, want 403", w.Code)
	}
	if pub.count() != 0 {
		t.Error("must NOT publish with wrong token")
	}
}

func TestWebhook_EmptyBody_Returns400(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)
	cancel := startPool(t, gw)
	defer cancel()

	r := httptest.NewRequest("POST", "/webhook", strings.NewReader(""))
	r.Header.Set("X-Telegram-Bot-Api-Secret-Token", "test-secret")
	w := httptest.NewRecorder()
	gw.HandleWebhook(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("got %d, want 400", w.Code)
	}
}

func TestWebhook_QueueFull_Returns503(t *testing.T) {
	// Worker blocks for 5s → queue fills → overflow → 503
	pub := &mockPub{delay: 5 * time.Second}
	gw := newGW(t, 1, 1, pub) // 1 worker, queue=1
	cancel := startPool(t, gw)
	defer cancel()

	body := `{"update_id":1,"message":{}}`

	// Fire job1 and job2 in background (they will block on done channel)
	// job1 → worker picks it up (blocks 5s)
	// job2 → sits in queue (capacity=1)
	// Fire 2 blocking jobs in background
	go gw.HandleWebhook(httptest.NewRecorder(), post(body, "test-secret"))
	go gw.HandleWebhook(httptest.NewRecorder(), post(body, "test-secret"))
	time.Sleep(30 * time.Millisecond) // let both goroutines submit their jobs

	// job3 → queue is full → must get 503 immediately (non-blocking)
	w := httptest.NewRecorder()
	gw.HandleWebhook(w, post(body, "test-secret"))

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("overload: got %d, want 503", w.Code)
	}
}

// TestWebhook_NATSError_Returns503 is a plan 010 §0A regression test: a
// publish failure must never be reported to Telegram as success (that was
// the actual bug — an update could vanish forever the moment NATS had a
// transient problem, with no signal for Telegram to retry). dispatcher
// already dedups on (bot_label, update_id) before doing any real work, so
// a retried delivery after a 503 is safe.
func TestWebhook_NATSError_Returns503(t *testing.T) {
	pub := &mockPub{failNext: true}
	gw := newGW(t, 4, 64, pub)
	cancel := startPool(t, gw)
	defer cancel()

	w := httptest.NewRecorder()
	gw.HandleWebhook(w, post(`{"update_id":1,"message":{}}`, "test-secret"))

	if w.Code == http.StatusOK {
		t.Fatal("publish failure must never return 200 — Telegram would never retry a lost update")
	}
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("nats fail: got %d, want 503", w.Code)
	}
}

func TestPool_ConcurrentThroughput(t *testing.T) {
	const (
		workers = 16
		jobs    = 500
	)

	pub := &mockPub{}
	gw := newGW(t, workers, jobs*2, pub)
	cancel := startPool(t, gw)
	defer cancel()

	var wg sync.WaitGroup
	for i := 0; i < jobs; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			w := httptest.NewRecorder()
			gw.HandleWebhook(w, post(
				fmt.Sprintf(`{"update_id":%d,"message":{}}`, id),
				"test-secret",
			))
			if w.Code != http.StatusOK {
				t.Errorf("job %d: status %d", id, w.Code)
			}
		}(i)
	}
	wg.Wait()

	if got := pub.count(); got != jobs {
		t.Errorf("published %d, want %d", got, jobs)
	}
}

func TestPool_GracefulDrain(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 8, 256, pub)
	cancel := startPool(t, gw)

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			gw.HandleWebhook(
				httptest.NewRecorder(),
				post(fmt.Sprintf(`{"update_id":%d,"message":{}}`, id), "test-secret"),
			)
		}(i)
	}
	wg.Wait()

	cancel() // signal shutdown
	time.Sleep(50 * time.Millisecond)

	if got := pub.count(); got != 50 {
		t.Errorf("after drain: published %d, want 50", got)
	}
}

func TestPool_WorkersBusyDuringSlowPublish(t *testing.T) {
	pub := &mockPub{delay: 50 * time.Millisecond}
	gw := newGW(t, 4, 64, pub)
	cancel := startPool(t, gw)
	defer cancel()

	// Fire 4 concurrent requests (== workers count)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			gw.HandleWebhook(
				httptest.NewRecorder(),
				post(fmt.Sprintf(`{"update_id":%d,"message":{}}`, id), "test-secret"),
			)
		}(i)
	}

	time.Sleep(10 * time.Millisecond) // let workers grab the jobs
	busy := gw.WorkersBusy()
	wg.Wait()

	if busy < 1 {
		t.Errorf("expected >= 1 busy worker, got %d", busy)
	}
}

func TestHealth_JSON(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)

	w := httptest.NewRecorder()
	gw.HandleHealth(w, httptest.NewRequest("GET", "/health", nil))

	if w.Code != http.StatusOK {
		t.Errorf("health: got %d, want 200", w.Code)
	}

	var resp struct {
		Status string `json:"status"`
		Pool   struct {
			WorkersBusy int64 `json:"workers_busy"`
			QueueLen    int64 `json:"queue_len"`
			QueueCap    int64 `json:"queue_cap"`
		} `json:"pool"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Status != "ok" {
		t.Errorf("status field: %q", resp.Status)
	}
	if resp.Pool.QueueCap != 64 {
		t.Errorf("queue_cap: got %d, want 64", resp.Pool.QueueCap)
	}
}

func TestPool_NoTokenCheck_WhenSecretEmpty(t *testing.T) {
	// If TELEGRAM_SECRET_TOKEN is empty, any request passes through
	pub := &mockPub{}
	gw := gateway.NewWithPool(pub, 4, 64, "" /*no secret*/, "8080", logger.Nop())
	cancel := startPool(t, gw)
	defer cancel()

	// No token header at all
	r := httptest.NewRequest("POST", "/webhook", strings.NewReader(`{"update_id":99,"message":{}}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	gw.HandleWebhook(w, r)

	if w.Code != http.StatusOK {
		t.Errorf("no-token-mode: got %d, want 200", w.Code)
	}
}

// ── Race detector smoke test ───────────────────────────────────────────────────

func TestPool_NoRaceCondition(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 8, 128, pub)
	cancel := startPool(t, gw)
	defer cancel()

	var done atomic.Int64
	var wg sync.WaitGroup

	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			gw.HandleWebhook(
				httptest.NewRecorder(),
				post(fmt.Sprintf(`{"update_id":%d,"message":{}}`, id), "test-secret"),
			)
			done.Add(1)
		}(i)
	}
	wg.Wait()

	if int(done.Load()) != 200 {
		t.Errorf("only %d/200 completed", done.Load())
	}
}
