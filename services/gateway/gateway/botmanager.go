package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// defaultBotLabels covers bot1..bot10 — the labels BOT_LABELS defaults to
// when unset. A bot only actually activates if BOT_TOKEN_<LABEL> is set.
const defaultBotLabels = "bot1,bot2,bot3,bot4,bot5,bot6,bot7,bot8,bot9,bot10"

// BotConfig describes one configured bot, read from env.
type BotConfig struct {
	Label string
	Token string
	Mode  string // "polling" or "webhook"
}

// LoadBotsFromEnv reads BOT_LABELS (default bot1..bot10) and, for each label,
// BOT_TOKEN_<LABEL> (required to activate that bot — missing token = skipped)
// and BOT_MODE_<LABEL> (default "polling", used for local/dev; flip to
// "webhook" per bot for production with no code change).
func LoadBotsFromEnv() []BotConfig {
	labels := strings.Split(sharedcfg.Env("BOT_LABELS", defaultBotLabels), ",")

	var bots []BotConfig
	for _, label := range labels {
		label = strings.TrimSpace(label)
		if label == "" {
			continue
		}
		upper := strings.ToUpper(label)

		token := sharedcfg.Env("BOT_TOKEN_"+upper, "")
		if token == "" {
			continue
		}

		mode := strings.ToLower(sharedcfg.Env("BOT_MODE_"+upper, "polling"))
		if mode != "webhook" {
			mode = "polling"
		}

		bots = append(bots, BotConfig{Label: label, Token: token, Mode: mode})
	}
	return bots
}

// validateWebhookSecretRequirement implements plan 012 §12 Phase B item 1:
// any bot in "webhook" mode exposes a real public HTTP route receiving live
// Telegram traffic — running that without a secret token means anyone who
// finds the URL can inject forged updates. Polling-mode bots make no
// inbound HTTP call at all, so they're exempt. allowInsecure must be the
// exact string "true" — the explicit, opt-in dev/test escape hatch the
// plan calls for, never a silent default.
func validateWebhookSecretRequirement(bots []BotConfig, secretToken, allowInsecure string) error {
	if secretToken != "" || allowInsecure == "true" {
		return nil
	}
	for _, b := range bots {
		if b.Mode == "webhook" {
			return fmt.Errorf("bot %q is configured for webhook mode but TELEGRAM_SECRET_TOKEN is unset — set it, or set GATEWAY_ALLOW_INSECURE_WEBHOOK=true for local/test use only", b.Label)
		}
	}
	return nil
}

// Registry is the subset of pgstore.Store the manager needs to persist bot
// identity/mode — an interface so tests can supply a mock instead of a real
// Postgres connection.
type Registry interface {
	UpsertBotRegistry(ctx context.Context, id int64, label, username, tokenHash, mode, webhookPath string) error
	TouchBotSeen(ctx context.Context, label string) error
}

// Manager runs one Poller or webhook-mode Gateway per configured bot
// (bot1..bot10), plus a single shared HTTP server for all webhook bots.
type Manager struct {
	pub             RawPublisher
	registry        Registry
	ingress         IngressRegistry
	ingressLeaseTTL time.Duration
	log             *logger.Logger
	httpPort        string
	secretToken     string
	pollTimeout     time.Duration

	pollers  []*Poller
	webhooks map[string]*Gateway // label -> gateway, webhook-mode bots only

	// touchMu/lastTouch/touchEvery throttle TouchBotSeen — see
	// touchBotSeen's own doc comment for why.
	touchMu    sync.Mutex
	lastTouch  map[string]time.Time
	touchEvery time.Duration
}

// NewManager creates a Manager using environment variables for HTTP port,
// webhook secret, and poll timeout. ingress may be nil to disable ownership
// filtering (e.g. a single-bot deployment).
func NewManager(pub RawPublisher, registry Registry, ingress IngressRegistry, log *logger.Logger) *Manager {
	return &Manager{
		pub:             pub,
		registry:        registry,
		ingress:         ingress,
		ingressLeaseTTL: sharedcfg.Duration("INGRESS_LEASE_TTL", 30*time.Second),
		log:             log,
		httpPort:        sharedcfg.Env("HTTP_PORT", "8080"),
		secretToken:     sharedcfg.Env("TELEGRAM_SECRET_TOKEN", ""),
		pollTimeout:     sharedcfg.Duration("GATEWAY_POLL_TIMEOUT", 30*time.Second),
		webhooks:        map[string]*Gateway{},
		lastTouch:       map[string]time.Time{},
		touchEvery:      sharedcfg.Duration("GATEWAY_TOUCH_BOT_INTERVAL", 15*time.Second),
	}
}

// touchBotSeen throttles Registry.TouchBotSeen to at most once per
// touchEvery per bot label. Found 2026-08-17 via a load test: both call
// sites below used to call TouchBotSeen unconditionally — a webhook-mode
// bot fired it on *every single incoming update*. Under sustained load
// this meant thousands of concurrent `UPDATE bots ... WHERE label = $1`
// statements per second all contending for the same single row; Postgres
// serializes same-row updates, so this queued into a growing backlog of
// blocked connections that starved the entire service's connection pool
// for every other query, not just this one (confirmed live: 19 of 21
// active connections stuck in Lock wait, all on this exact statement,
// while a completely unrelated consumer — behavior-analyzer — appeared to
// have stalled processing entirely). TouchBotSeen's own doc comment
// already says what it is: "a simple liveness signal, not a delivery
// guarantee" — it never needed sub-second freshness.
func (m *Manager) touchBotSeen(label string) {
	m.touchMu.Lock()
	last, seenBefore := m.lastTouch[label]
	now := time.Now()
	if seenBefore && now.Sub(last) < m.touchEvery {
		m.touchMu.Unlock()
		return
	}
	m.lastTouch[label] = now
	m.touchMu.Unlock()
	go func() { _ = m.registry.TouchBotSeen(context.Background(), label) }()
}

func (m *Manager) Name() string { return "gateway" }

// Start resolves each configured bot's identity via getMe, upserts it into
// the Postgres bot registry, then launches its poller or webhook route.
// Blocks until ctx is cancelled.
func (m *Manager) Start(ctx context.Context) error {
	bots := LoadBotsFromEnv()
	if len(bots) == 0 {
		return fmt.Errorf("no bots configured — set BOT_TOKEN_<LABEL> for at least one label in BOT_LABELS (default %s)", defaultBotLabels)
	}

	if err := validateWebhookSecretRequirement(bots, m.secretToken, sharedcfg.Env("GATEWAY_ALLOW_INSECURE_WEBHOOK", "")); err != nil {
		return err
	}

	workers := sharedcfg.Int("GATEWAY_POOL_WORKERS", 32)
	queueSize := sharedcfg.Int("GATEWAY_POOL_QUEUE", 4096)

	for _, b := range bots {
		id, username, err := resolveBotIdentity(ctx, b.Token)
		if err != nil {
			m.log.Warn("bot identity resolution failed — skipping",
				logger.String("label", b.Label), logger.Error(err))
			continue
		}

		webhookPath := ""
		if b.Mode == "webhook" {
			webhookPath = "/webhook/" + b.Label
		}
		if err := m.registry.UpsertBotRegistry(ctx, id, b.Label, username, tokenHash(b.Token), b.Mode, webhookPath); err != nil {
			m.log.Warn("bot registry upsert failed", logger.String("label", b.Label), logger.Error(err))
		}

		m.log.Info("bot registered",
			logger.String("label", b.Label),
			logger.Int64("telegram_id", id),
			logger.String("username", username),
			logger.String("mode", b.Mode),
		)

		label := b.Label
		touch := func() { m.touchBotSeen(label) }

		switch b.Mode {
		case "webhook":
			m.webhooks[label] = NewForBot(m.pub, label, id, m.ingress, m.ingressLeaseTTL, workers, queueSize, m.secretToken, m.httpPort, m.log)
		default:
			m.pollers = append(m.pollers, newPoller(label, id, b.Token, m.pub, m.ingress, m.ingressLeaseTTL, m.pollTimeout, touch, m.log))
		}
	}

	if len(m.webhooks) == 0 && len(m.pollers) == 0 {
		return fmt.Errorf("no bot identities could be resolved — check BOT_TOKEN_* values")
	}

	var wg sync.WaitGroup
	for _, p := range m.pollers {
		wg.Add(1)
		go func(p *Poller) {
			defer wg.Done()
			p.Run(ctx)
		}(p)
	}
	for _, gw := range m.webhooks {
		wg.Add(1)
		go func(gw *Gateway) {
			defer wg.Done()
			gw.StartPool(ctx)
		}(gw)
	}
	if len(m.webhooks) > 0 {
		m.startHTTPServer(ctx)
	}

	<-ctx.Done()
	wg.Wait()
	return nil
}

// startHTTPServer mounts one /webhook/<label> + /health/<label> route pair
// per webhook-mode bot on a single shared server, plus an aggregate /health.
func (m *Manager) startHTTPServer(ctx context.Context) {
	mux := http.NewServeMux()
	for label, gw := range m.webhooks {
		mux.HandleFunc("/webhook/"+label, m.wrapWebhook(label, gw))
		mux.HandleFunc("/health/"+label, gw.HandleHealth)
	}
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	srv := hardenedServer(":"+m.httpPort, mux)

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	go func() {
		m.log.Info("gateway webhook server listening",
			logger.String("port", m.httpPort), logger.Int("bots", len(m.webhooks)))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.log.Error("webhook server error", logger.Error(err))
		}
	}()
}

// wrapWebhook delegates to the bot's Gateway and best-effort touches
// last_seen_at — a simple liveness signal, not a delivery guarantee (see
// touchBotSeen's own doc comment for why this is throttled, not called
// unconditionally on every request).
func (m *Manager) wrapWebhook(label string, gw *Gateway) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		gw.HandleWebhook(w, r)
		m.touchBotSeen(label)
	}
}
