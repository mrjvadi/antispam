// Package bootstrap wires shared infrastructure for every service binary.
// Each cmd/main.go calls bootstrap.Run with its service function — this keeps
// every main.go to ~15 lines while ensuring consistent SIGTERM handling,
// metrics server, and infra initialisation across all services.
package bootstrap

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/mrjvadi/antispamV2/shared/botregistry"
	"github.com/mrjvadi/antispamV2/shared/commands"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/deadletter"
	"github.com/mrjvadi/antispamV2/shared/features"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/natsclient"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// Infra holds every shared client a service might need.
// Services that don't need PG (e.g. gateway) just ignore that field.
type Infra struct {
	Log      *logger.Logger
	JS       jetstream.JetStream
	Redis    *redisstore.Store
	PG       *pgstore.Store
	Mongo    *mongostore.Store
	Settings *groupsettings.Store
	// Features is the fleet-wide capability kill-switch (shared/features).
	Features   *features.Store
	Bots       *botregistry.Store
	DeadLetter *deadletter.Store
	Scheduler  *scheduler.Store
	Pub        *publisher.Publisher
	Base       sharedcfg.Base
}

// ServiceFunc is the signature every service's Start function must satisfy.
type ServiceFunc func(ctx context.Context, inf Infra) error

// Run wires shared infra, starts a /metrics server, registers SIGTERM,
// then calls fn. Blocks until fn returns or the process is signalled.
func Run(serviceName string, fn ServiceFunc) {
	log := logger.New(os.Getenv("LOG_LEVEL"))
	base := sharedcfg.LoadBase(serviceName)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// ── Tracing (prog.md §30) ─────────────────────────────────────────────────
	shutdownTracing, err := tracer.InitProvider(ctx, base.Otel.ServiceName, base.Otel.Endpoint, base.Otel.Enabled)
	if err != nil {
		log.Warn("otel init failed — continuing with no-op tracing", logger.Error(err))
	}
	defer func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutCancel()
		_ = shutdownTracing(shutCtx)
	}()

	// ── NATS ─────────────────────────────────────────────────────────────────
	nc, err := natsclient.Connect(base.NATS.URL, serviceName, log)
	if err != nil {
		log.Fatal("nats connect", logger.Error(err))
	}
	defer nc.Drain()

	js, err := natsclient.BootstrapStream(ctx, nc)
	if err != nil {
		log.Fatal("bootstrap stream", logger.Error(err))
	}

	// Locale catalog distribution (shared/locale/kv.go): services/
	// locale-service is the single owner of config/locale/ and pushes the
	// merged catalog over JetStream KV; every other service just watches,
	// no disk access or ConfigMap mount of its own needed. Best-effort —
	// a locale problem must never block startup, so this runs in the
	// background and only ever upgrades the embedded baseline this binary
	// already shipped with.
	locale.Watch(ctx, js, log)
	locale.WatchEmoji(ctx, js, log)
	commands.Watch(ctx, js, log)

	// ── Redis ─────────────────────────────────────────────────────────────────
	redis := redisstore.New(base.Redis.Addr, base.Redis.Password, base.Redis.DB, base.Redis.PoolSize, base.Redis.MinIdleConns)
	if err := redis.Ping(ctx); err != nil {
		log.Fatal("redis ping", logger.Error(err))
	}

	// ── PostgreSQL ────────────────────────────────────────────────────────────
	pg, err := pgstore.New(log)
	if err != nil {
		log.Fatal("pgstore init", logger.Error(err))
	}
	if err := pg.Ping(ctx); err != nil {
		log.Fatal("postgres ping", logger.Error(err))
	}
	defer pg.Close()

	// ── MongoDB ───────────────────────────────────────────────────────────────
	mongo, err := mongostore.New(ctx, base.Mongo.URI, base.Mongo.DB)
	if err != nil {
		log.Fatal("mongostore init", logger.Error(err))
	}
	if err := mongo.Ping(ctx); err != nil {
		log.Fatal("mongo ping", logger.Error(err))
	}
	defer mongo.Close(context.Background())
	// EnsureIndexes is idempotent (creating an already-existing index is a
	// no-op) — safe to call from every service on every startup, matching
	// how migrations already run unconditionally on the Postgres side.
	if err := mongo.EnsureIndexes(ctx); err != nil {
		log.Warn("mongo index creation failed — continuing without it", logger.Error(err))
	}

	// ── Group Settings (Redis-cached snapshot over Mongo) ────────────────────
	settingsTTL := sharedcfg.Duration("GROUP_SETTINGS_CACHE_TTL", 30*time.Minute)
	settings := groupsettings.New(mongo, redis, settingsTTL, log)

	// ── Publisher ─────────────────────────────────────────────────────────────
	pub := publisher.New(js, base.NATS.PublishTimeout, log)

	// ── Bot Registry (Postgres membership + Redis lease/health/candidates) ───
	candidatesTTL := sharedcfg.Duration("BOT_CANDIDATES_CACHE_TTL", 5*time.Minute)
	bots := botregistry.New(pg, redis, pub, candidatesTTL, log)

	// ── Dead-letter store ─────────────────────────────────────────────────────
	dl := deadletter.New(pg, log)

	// ── Durable scheduler (prog.md §22) ───────────────────────────────────────
	sched := scheduler.New(pg, log)
	// Redis/Lua hot index (plan 018 §Phase C.3) — safe to enable
	// unconditionally here since redis is already connected and ping-
	// checked above; Postgres stays the sole source of truth, so if Redis
	// later becomes unavailable the scheduler just falls back to its
	// existing 5s poll, nothing is lost.
	sched.EnableHotIndex(redis)

	inf := Infra{
		Log:        log,
		JS:         js,
		Redis:      redis,
		PG:         pg,
		Mongo:      mongo,
		Settings:   settings,
		Features:   features.NewStoreWithRedis(mongo, redis, log),
		Bots:       bots,
		DeadLetter: dl,
		Scheduler:  sched,
		Pub:        pub,
		Base:       base,
	}

	// ── Metrics + health/readiness HTTP server ────────────────────────────────
	metricsPort := sharedcfg.Env("METRICS_PORT", "9090")
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/healthz", Healthz)
	mux.HandleFunc("/readyz", Readyz(nc, redis, pg, mongo))
	metricsSrv := &http.Server{
		Addr:    ":" + metricsPort,
		Handler: mux,
	}
	go func() {
		log.Info("metrics/health listening", logger.String("port", metricsPort))
		if err := metricsSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("metrics server error", logger.Error(err))
		}
	}()

	// ── Graceful shutdown ─────────────────────────────────────────────────────
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		sig := <-quit
		log.Info("shutdown signal received",
			logger.String("service", serviceName),
			logger.String("signal", sig.String()),
		)
		cancel()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutCancel()
		_ = metricsSrv.Shutdown(shutCtx)
	}()

	log.Info("service starting", logger.String("name", serviceName))

	if err := fn(ctx, inf); err != nil && err != context.Canceled {
		log.Error("service exited with error",
			logger.String("name", serviceName),
			logger.Error(err),
		)
		os.Exit(1)
	}

	log.Info("service stopped cleanly", logger.String("name", serviceName))
}
