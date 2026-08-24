package gateway

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/natsclient"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// ── Metrics ───────────────────────────────────────────────────────────────────

var (
	webhookLatency = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "gateway_webhook_latency_seconds",
		Help:    "End-to-end latency from receipt to HTTP 200",
		Buckets: []float64{0.001, 0.002, 0.005, 0.01, 0.025, 0.05},
	})
	webhookTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "gateway_webhook_total",
		Help: "Total webhook requests by status",
	}, []string{"status"})
	poolQueueLen = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "gateway_pool_queue_length",
		Help: "Jobs waiting in the worker pool queue",
	})
	poolDropped = promauto.NewCounter(prometheus.CounterOpts{
		Name: "gateway_pool_dropped_total",
		Help: "Requests dropped because the pool queue was full",
	})
	poolWorkersBusy = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "gateway_pool_workers_busy",
		Help: "Worker goroutines currently processing a job",
	})
)

// ── RawPublisher ──────────────────────────────────────────────────────────────

// RawPublisher is the only thing the pool needs from NATS.
// The real *publisher.Publisher satisfies this interface.
// Tests use a mock.
type RawPublisher interface {
	PublishRaw(ctx context.Context, subject string, payload []byte) error
}

// ── job ───────────────────────────────────────────────────────────────────────

type job struct {
	ctx  context.Context
	body []byte
	done chan<- error // buffered(1) — worker never blocks
}

// ── Pool ──────────────────────────────────────────────────────────────────────

// Pool is a fixed-size goroutine pool for NATS publishing.
//
// Why a pool instead of goroutine-per-request?
//   - Under a spike, unlimited goroutines pile up waiting on NATS → OOM.
//   - A bounded queue gives predictable memory and explicit back-pressure.
//   - When queue is full we return 503; Telegram retries after a few seconds.
//   - Prometheus gauges (queue_len, workers_busy) give real-time visibility.
//
// Race-safety:
//   - The queue channel is the only shared state between HTTP goroutines and
//     workers. Channels are safe by construction.
//   - drain() waits for all workers to exit before returning. Workers exit
//     cleanly when ctx is cancelled — they do NOT read a closed channel.
//     The channel is never closed; it is simply abandoned after workers stop.
type Pool struct {
	pub     RawPublisher
	subject string
	queue   chan job
	workers int
	busy    atomic.Int64
	wg      sync.WaitGroup
	log     *logger.Logger
}

func newPool(pub RawPublisher, subject string, workers, queueSize int, log *logger.Logger) *Pool {
	return &Pool{
		pub:     pub,
		subject: subject,
		queue:   make(chan job, queueSize),
		workers: workers,
		log:     log,
	}
}

// Start launches workers and blocks until ctx is cancelled, then drains.
func (p *Pool) Start(ctx context.Context) {
	for i := range p.workers {
		p.wg.Add(1)
		go p.work(ctx, i)
	}
	p.log.Info("pool started",
		logger.Int("workers", p.workers),
		logger.Int("queue_cap", cap(p.queue)),
	)
	// Block until shutdown is requested
	<-ctx.Done()
	// Wait for all workers to finish their current job and exit.
	// We do NOT close the queue — workers exit via ctx.Done() select arm.
	p.wg.Wait()
	p.log.Info("pool drained")
}

// submit enqueues a job without blocking. Returns false when queue is full.
func (p *Pool) submit(j job) bool {
	select {
	case p.queue <- j:
		poolQueueLen.Inc()
		return true
	default:
		return false
	}
}

func (p *Pool) work(ctx context.Context, id int) {
	defer p.wg.Done()
	for {
		select {
		case j := <-p.queue:
			poolQueueLen.Dec()
			p.busy.Add(1)
			poolWorkersBusy.Inc()

			err := p.pub.PublishRaw(j.ctx, p.subject, j.body)
			j.done <- err // buffered — never blocks

			p.busy.Add(-1)
			poolWorkersBusy.Dec()

			if err != nil {
				p.log.Error("publish failed",
					logger.Int("worker_id", id),
					logger.Error(err),
				)
			}

		case <-ctx.Done():
			// Drain remaining items in queue before exiting
			for {
				select {
				case j := <-p.queue:
					poolQueueLen.Dec()
					p.busy.Add(1)
					poolWorkersBusy.Inc()
					err := p.pub.PublishRaw(j.ctx, p.subject, j.body)
					j.done <- err
					p.busy.Add(-1)
					poolWorkersBusy.Dec()
				default:
					return // queue empty, exit
				}
			}
		}
	}
}

// ── Gateway ───────────────────────────────────────────────────────────────────

type Gateway struct {
	pub             RawPublisher
	pool            *Pool
	botLabel        string
	botID           int64
	ingress         IngressRegistry
	ingressLeaseTTL time.Duration
	ingressCache    *ownershipCache
	secretToken     string
	port            string
	log             *logger.Logger
}

// New creates a Gateway using environment variables for configuration.
// It publishes under the "default" bot label — used for a single-bot
// deployment. Multi-bot deployments go through BotManager/NewForBot instead.
func New(pub RawPublisher, log *logger.Logger) *Gateway {
	return NewWithPool(
		pub,
		sharedcfg.Int("GATEWAY_POOL_WORKERS", 32),
		sharedcfg.Int("GATEWAY_POOL_QUEUE", 4096),
		sharedcfg.Env("TELEGRAM_SECRET_TOKEN", ""),
		sharedcfg.Env("HTTP_PORT", "8080"),
		log,
	)
}

// NewWithPool creates a Gateway with explicit parameters — used by unit tests.
// Ingress ownership is disabled (nil registry): single-bot/dev-mode gateways
// have nothing to arbitrate ownership against.
func NewWithPool(pub RawPublisher, workers, queueSize int, secretToken, port string, log *logger.Logger) *Gateway {
	return NewForBot(pub, "default", 0, nil, 0, workers, queueSize, secretToken, port, log)
}

// NewForBot creates a Gateway that publishes raw updates under a specific
// bot label's subject (telegram.updates.raw.<label>). Used by BotManager to
// run one webhook route + worker pool per bot configured in "webhook" mode.
// ingress may be nil to disable ownership filtering (e.g. a single-bot
// deployment where duplicate-bot-in-group can't happen).
func NewForBot(pub RawPublisher, label string, botID int64, ingress IngressRegistry, ingressLeaseTTL time.Duration, workers, queueSize int, secretToken, port string, log *logger.Logger) *Gateway {
	subject := fmt.Sprintf(models.SubjectRawFmt, label)
	return &Gateway{
		pub:             pub,
		pool:            newPool(pub, subject, workers, queueSize, log),
		botLabel:        label,
		botID:           botID,
		ingress:         ingress,
		ingressLeaseTTL: ingressLeaseTTL,
		ingressCache:    newOwnershipCache(sharedcfg.Duration("GATEWAY_INGRESS_CACHE_TTL", 2*time.Second)),
		secretToken:     secretToken,
		port:            port,
		log:             log,
	}
}

func (g *Gateway) Name() string { return "gateway" }

// Start wires the HTTP server and launches the worker pool.
func (g *Gateway) Start(ctx context.Context) error {
	go g.pool.Start(ctx)
	return g.listenAndServe(ctx)
}

// StartPool starts only the pool — tests that call HandleWebhook directly use this.
func (g *Gateway) StartPool(ctx context.Context) {
	g.pool.Start(ctx)
}

// WorkersBusy returns how many workers are currently publishing.
func (g *Gateway) WorkersBusy() int64 { return g.pool.busy.Load() }

// hardenedServer builds the *http.Server config both gateway.go's own
// listenAndServe and botmanager.go's startHTTPServer use — factored out so
// the two HTTP entry points this package exposes can never silently drift
// apart on timeout hardening (plan 012 §12 Phase B item 2: header/idle
// timeout). ReadHeaderTimeout in particular defends against a slow-headers
// (Slowloris-style) client tying up a connection indefinitely; IdleTimeout
// bounds how long an idle keep-alive connection is held open.
func hardenedServer(addr string, mux http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadTimeout:       5 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 13,
	}
}

func (g *Gateway) listenAndServe(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/webhook", g.HandleWebhook)
	mux.HandleFunc("/health", g.HandleHealth)

	srv := hardenedServer(":"+g.port, mux)

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	g.log.Info("gateway listening", logger.String("port", g.port))
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// ── HTTP handlers ─────────────────────────────────────────────────────────────

// HandleWebhook is the main entry point for Telegram webhooks.
// It is exported so unit tests can drive it directly without starting a server.
func (g *Gateway) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	_, _ = tracer.Start(r.Context(), "gateway.webhook")

	// 1. Method + content type (plan 012 §12 Phase B item 2) — Telegram's
	// webhook always sends POST with application/json; anything else is
	// either a misconfigured probe or a scanner, rejected cheaply before
	// any body is read.
	if r.Method != http.MethodPost {
		webhookTotal.WithLabelValues("method_not_allowed").Inc()
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		webhookTotal.WithLabelValues("bad_content_type").Inc()
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	// 2. Validate Telegram secret token (constant-time → no timing attacks)
	if g.secretToken != "" {
		got := r.Header.Get("X-Telegram-Bot-Api-Secret-Token")
		if subtle.ConstantTimeCompare([]byte(got), []byte(g.secretToken)) != 1 {
			webhookTotal.WithLabelValues("forbidden").Inc()
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}

	// 3. Read body — http.MaxBytesReader (not a plain io.LimitReader, which
	// only truncates silently) so an oversized body is a distinguishable
	// error rather than a truncated-JSON parse failure further downstream.
	// The cap is natsclient.MaxRawUpdatePayloadBytes (plan 012 §12 Phase B
	// item 3), not an independently-chosen number, so "accepted here" always
	// means "publishable to NATS."
	r.Body = http.MaxBytesReader(w, r.Body, natsclient.MaxRawUpdatePayloadBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			webhookTotal.WithLabelValues("too_large").Inc()
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
		webhookTotal.WithLabelValues("bad_request").Inc()
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if len(body) == 0 {
		webhookTotal.WithLabelValues("bad_request").Inc()
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	// 3b. Structural preflight (plan 012 §12 Phase B item 4) — valid UTF-8
	// JSON object, has update_id, exactly one recognized update kind, and
	// within the nesting/array budget. No moderation logic here — this
	// never inspects message content, only shape. Also extracts the group
	// id/bypass flag allowIngress needs below, in this same pass, instead
	// of a second full parse of body (see preflightUpdate's own doc
	// comment for why).
	groupID, bypass, probeOK, err := preflightUpdate(body)
	if err != nil {
		webhookTotal.WithLabelValues("invalid_update").Inc()
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	// 3c. Ingress ownership check (prog.md §5) — drop silently (still 200,
	// Telegram must not retry) if another bot owns this group's lease.
	if !allowIngress(r.Context(), g.ingress, g.botID, g.ingressLeaseTTL, groupID, bypass, probeOK, g.log, g.ingressCache) {
		webhookTotal.WithLabelValues("dropped_non_ingress").Inc()
		w.WriteHeader(http.StatusOK)
		return
	}

	// 4. Submit to pool — non-blocking
	done := make(chan error, 1)
	if !g.pool.submit(job{ctx: r.Context(), body: body, done: done}) {
		poolDropped.Inc()
		webhookTotal.WithLabelValues("overload").Inc()
		g.log.Warn("pool queue full — shedding",
			logger.Int("queue_cap", cap(g.pool.queue)),
			logger.Int64("workers_busy", g.pool.busy.Load()),
		)
		http.Error(w, "overloaded", http.StatusServiceUnavailable)
		return
	}

	// 5. Wait for worker to finish publishing, then respond.
	//    We wait (rather than fire-and-forget) to guarantee durable delivery
	//    before returning 200 (plan 010 §0A). A publish failure must never
	//    be reported as success: Telegram's webhook contract is that a
	//    non-2xx response means "retry me" — swallowing the error into a
	//    200 here would make the update vanish forever the moment NATS has
	//    a transient problem, with no signal to Telegram that anything went
	//    wrong. A retried delivery is safe: dispatcher already dedups on
	//    (bot_label, update_id) before doing any real work (see
	//    IsDuplicateUpdate), so a webhook retry after a 503 costs one cheap
	//    Redis lookup, never a duplicate side effect.
	select {
	case publishErr := <-done:
		if publishErr != nil {
			g.log.Error("nats publish error", logger.Error(publishErr))
			webhookTotal.WithLabelValues("publish_error").Inc()
			http.Error(w, "publish failed", http.StatusServiceUnavailable)
			return
		}
		webhookTotal.WithLabelValues("ok").Inc()
	case <-r.Context().Done():
		webhookTotal.WithLabelValues("client_gone").Inc()
		return
	}

	webhookLatency.Observe(time.Since(start).Seconds())
	w.WriteHeader(http.StatusOK)
}

// HandleHealth returns pool metrics as JSON.
func (g *Gateway) HandleHealth(w http.ResponseWriter, r *http.Request) {
	busy := g.pool.busy.Load()
	qLen := int64(len(g.pool.queue))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w,
		`{"status":"ok","pool":{"workers_busy":%d,"queue_len":%d,"queue_cap":%d}}`,
		busy, qLen, cap(g.pool.queue),
	)
}
