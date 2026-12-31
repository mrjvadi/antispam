package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	"github.com/mrjvadi/antispamV2/shared/botregistry"
	"github.com/mrjvadi/antispamV2/shared/commands"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/deadletter"
	"github.com/mrjvadi/antispamV2/shared/features"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/natsclient"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
	"github.com/mrjvadi/antispamV2/shared/tracer"

	"github.com/mrjvadi/antispamV2/db/runner"
	"github.com/mrjvadi/antispamV2/services/action-worker/actionworker"
	"github.com/mrjvadi/antispamV2/services/behavior-analyzer/behavioranalyzer"
	"github.com/mrjvadi/antispamV2/services/command-handler/cmdhandler"
	"github.com/mrjvadi/antispamV2/services/data-fetcher/datafetcher"
	"github.com/mrjvadi/antispamV2/services/dispatcher/dispatcher"
	"github.com/mrjvadi/antispamV2/services/events-manager/eventsmanager"
	"github.com/mrjvadi/antispamV2/services/gateway/gateway"
	"github.com/mrjvadi/antispamV2/services/group-intelligence/giservice"
	"github.com/mrjvadi/antispamV2/services/learning-worker/learningworker"
	"github.com/mrjvadi/antispamV2/services/locale-service/localesvc"
	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer"
	nsfwmodel "github.com/mrjvadi/antispamV2/services/nsfw-model/nsfwmodel"
	"github.com/mrjvadi/antispamV2/services/nsfw-scanner/nsfwscanner"
	"github.com/mrjvadi/antispamV2/services/orchestrator/orchestratorsvc"
	"github.com/mrjvadi/antispamV2/services/sybil-detection/sybil"
	"github.com/mrjvadi/antispamV2/services/userbot-login/loginsvc"
	"github.com/mrjvadi/antispamV2/services/userbot-pool/userbotpool"
	"github.com/mrjvadi/antispamV2/services/utility-market/utilitymarket"
)

// Service is the single interface every worker must satisfy.
type Service interface {
	Name() string
	Start(ctx context.Context) error
}

func main() {
	log := logger.New(os.Getenv("LOG_LEVEL"))
	defer log.Sync()

	svcName := os.Getenv("SERVICE")
	base := sharedcfg.LoadBase(svcName)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// ── Migrations ────────────────────────────────────────────────────────────
	migrationsDir := sharedcfg.Env("MIGRATIONS_DIR", "./db/migrations")
	if err := runMigrations(ctx, migrationsDir, log); err != nil {
		log.Fatal("migrations failed", logger.Error(err))
	}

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

	// ── Shared infra ──────────────────────────────────────────────────────────
	nc, err := natsclient.Connect(base.NATS.URL, svcName, log)
	if err != nil {
		log.Fatal("nats connect", logger.Error(err))
	}
	defer nc.Drain()

	js, err := natsclient.BootstrapStream(ctx, nc)
	if err != nil {
		log.Fatal("bootstrap stream", logger.Error(err))
	}

	// Mirrors shared/bootstrap.Run — the monolith entrypoint does not go
	// through it, so this needs the same explicit call to receive
	// locale-service's catalog pushes.
	locale.Watch(ctx, js, log)
	locale.WatchEmoji(ctx, js, log)
	commands.Watch(ctx, js, log)

	redis := redisstore.New(base.Redis.Addr, base.Redis.Password, base.Redis.DB, base.Redis.PoolSize, base.Redis.MinIdleConns)
	if err := redis.Ping(ctx); err != nil {
		log.Fatal("redis ping", logger.Error(err))
	}

	pg, err := pgstore.New(log)
	if err != nil {
		log.Fatal("pgstore init", logger.Error(err))
	}
	if err := pg.Ping(ctx); err != nil {
		log.Fatal("postgres ping", logger.Error(err))
	}
	defer pg.Close()

	mongo, err := mongostore.New(ctx, base.Mongo.URI, base.Mongo.DB)
	if err != nil {
		log.Fatal("mongostore init", logger.Error(err))
	}
	if err := mongo.Ping(ctx); err != nil {
		log.Fatal("mongo ping", logger.Error(err))
	}
	defer mongo.Close(context.Background())
	if err := mongo.EnsureIndexes(ctx); err != nil {
		log.Warn("mongo index creation failed — continuing without it", logger.Error(err))
	}

	pub := publisher.New(js, base.NATS.PublishTimeout, log)

	settingsTTL := sharedcfg.Duration("GROUP_SETTINGS_CACHE_TTL", 30*time.Minute)
	settings := groupsettings.New(mongo, redis, settingsTTL, log)
	featureStore := features.NewStoreWithRedis(mongo, redis, log)

	candidatesTTL := sharedcfg.Duration("BOT_CANDIDATES_CACHE_TTL", 5*time.Minute)
	bots := botregistry.New(pg, redis, pub, candidatesTTL, log)

	dl := deadletter.New(pg, log)

	sched := scheduler.New(pg, log)

	// group-intelligence's own config carries one required secret
	// (GROUPINTEL_HMAC_KEY — uid_hash cannot be computed without it) that
	// every other service in this monolith doesn't need, so it's loaded
	// and validated here explicitly, same fail-fast-at-startup reasoning
	// as services/group-intelligence/cmd/main.go's own standalone
	// entrypoint (§18 Phase C item 5) — a confusing per-event Redis error
	// buried in warn logs would be far worse than refusing to start.
	giCfg, err := giservice.LoadConfig()
	if err != nil {
		log.Fatal("group-intelligence config invalid", logger.Error(err))
	}

	// orchestratorsvc.NewService constructs a Docker Engine API client —
	// safe to do unconditionally for every service in this monolith
	// (unlike giCfg above) because client.NewClientWithOpts never dials
	// anything at construction time; API-version negotiation and every
	// real call happen lazily, on first actual use. A service that never
	// gets SERVICE=orchestrator never touches this value at all.
	orchestrator, err := orchestratorsvc.NewService(js, log)
	if err != nil {
		log.Fatal("orchestrator client init failed", logger.Error(err))
	}

	// ── Wire all services ─────────────────────────────────────────────────────
	all := map[string]Service{
		"gateway":            gateway.NewManager(pub, pg, bots, log),
		"dispatcher":         dispatcher.New(js, pub, redis, pg, settings, base.NATS, log),
		"message-analyzer":   msganalyzer.New(js, pub, redis, mongo, pg, settings, base.NATS, log),
		"command-handler":    cmdhandler.New(js, pub, redis, pg, mongo, settings, featureStore, bots, dl, sched, base.NATS, log),
		"events-manager":     eventsmanager.New(js, pub, redis, pg, settings, bots, sched, base.NATS, log),
		"sybil-detection":    sybil.New(js, pub, redis, sched, pg, base.NATS, log, sybil.WithSettings(settings)),
		"nsfw-scanner":       nsfwscanner.New(js, pub, mongo, settings, dl, base.NATS, log),
		"nsfw-model":         nsfwmodel.NewService(log, redis),
		"utility-market":     utilitymarket.New(js, pub, redis, settings, base.NATS, log),
		"data-fetcher":       datafetcher.New(pub, redis, log),
		"action-worker":      actionworker.New(js, pub, redis, pg, settings, bots, dl, sched, base.NATS, log),
		"locale-service":     localesvc.New(js, log),
		"behavior-analyzer":  behavioranalyzer.New(js, pg, base.NATS, log),
		"learning-worker":    learningworker.New(pg, settings, log),
		"group-intelligence": giservice.New(js, redis, bots, giCfg, base.NATS, log),
		// userbot-pool's own Config is loaded lazily inside Start (not
		// here) — see userbotpool.Service's own doc comment for why:
		// unlike group-intelligence, this must not make USERBOT_* env
		// vars required for every other service in this monolith.
		"userbot-pool": userbotpool.NewService(bots, pg, js, pub, settings, log),
		// userbot-login (2026-08-30 explicit user request): a service
		// whose only job is running one account's interactive login and
		// saving the session — see loginsvc's own package doc comment for
		// why this is a separate service from userbot-pool rather than a
		// mode of it. Same lazy-config reasoning as userbot-pool above.
		"userbot-login": loginsvc.NewLoginService(pg, js, pub, log),
		// orchestrator (2026-08-30 explicit user request): the ONLY
		// service in this fleet with /var/run/docker.sock mounted in —
		// see orchestratorsvc's own package doc comment for why that
		// access lives here and nowhere else (a socket mount is
		// host-root-equivalent; this service can only do the one narrow
		// thing it's asked, launch a userbot-login container for a slot).
		"orchestrator": orchestrator,
	}

	// ── Metrics + health/readiness server ────────────────────────────────────
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/healthz", bootstrap.Healthz)
	mux.HandleFunc("/readyz", bootstrap.Readyz(nc, redis, pg, mongo))
	// pprof — same internal-only :9090 port as /metrics, never exposed
	// publicly (see docker-compose.yml — only /webhook's HTTP_PORT is
	// published). Kept on unconditionally like /metrics itself, so a
	// live profile is always one `go tool pprof` away without a redeploy.
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	metricsSrv := &http.Server{Addr: ":9090", Handler: mux}
	go func() {
		if err := metricsSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("metrics server", logger.Error(err))
		}
	}()

	// ── Graceful shutdown ─────────────────────────────────────────────────────
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-quit
		log.Info("shutdown signal received")
		cancel()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutCancel()
		_ = metricsSrv.Shutdown(shutCtx)
	}()

	// ── Start ─────────────────────────────────────────────────────────────────
	if svcName != "" {
		svc, ok := all[svcName]
		if !ok {
			log.Fatal("unknown SERVICE",
				logger.String("name", svcName),
				logger.Strings("available", keys(all)),
			)
		}
		log.Info("starting", logger.String("service", svcName))
		if err := svc.Start(ctx); err != nil && err != context.Canceled {
			log.Error("service exited", logger.String("name", svcName), logger.Error(err))
			os.Exit(1)
		}
	} else {
		log.Info("SERVICE not set — starting ALL (dev mode)")
		errCh := make(chan error, len(all))
		for name, svc := range all {
			name, svc := name, svc
			go func() {
				log.Info("starting", logger.String("service", name))
				if err := svc.Start(ctx); err != nil && err != context.Canceled {
					errCh <- fmt.Errorf("%s: %w", name, err)
				}
			}()
		}
		select {
		case <-ctx.Done():
		case err := <-errCh:
			log.Error("service crashed", logger.Error(err))
			cancel()
		}
	}

	log.Info("shutdown complete")
}

func runMigrations(ctx context.Context, dir string, log *logger.Logger) error {
	dsn := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		sharedcfg.Env("POSTGRES_HOST", "localhost"),
		sharedcfg.Env("POSTGRES_PORT", "5432"),
		sharedcfg.Env("POSTGRES_USER", "tgmod"),
		sharedcfg.Env("POSTGRES_PASSWORD", ""),
		sharedcfg.Env("POSTGRES_DB", "tgmod"),
		sharedcfg.Env("POSTGRES_SSLMODE", "disable"),
	)
	r, err := runner.New(dsn, dir, log)
	if err != nil {
		return err
	}
	defer r.Close()
	return r.Run(ctx)
}

func keys(m map[string]Service) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
