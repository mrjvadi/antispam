package nsfwmodel

import (
	"context"
	"errors"
	"net/http"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// Service implements the work.go Service interface.
type Service struct {
	server *Server
	log    *logger.Logger
}

// NewService builds the production Service, its image classifier sharing
// its result cache fleet-wide via redisCache (nil is handled — the
// classifier just runs uncached, same as before this cache existed).
func NewService(log *logger.Logger, redisCache *redisstore.Store) *Service {
	return &Service{
		server: NewServerWithRedis(
			sharedcfg.Env("ONNX_ENDPOINT", ""), // empty = heuristic only
			sharedcfg.Float("NSFW_THRESHOLD", 0.85),
			sharedcfg.Float("PROFILE_THRESHOLD", 0.80),
			sharedcfg.Env("BOT_TOKEN", ""),
			sharedcfg.Int("MAX_FILE_MB", 20),
			":"+sharedcfg.Env("NSFW_HTTP_PORT", "8001"),
			log,
			redisCache,
		),
		log: log,
	}
}

func (s *Service) Name() string { return "nsfw-model" }

func (s *Service) Start(ctx context.Context) error {
	errCh := make(chan error, 1)
	go func() {
		if err := s.server.Start(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5000000000)
		defer cancel()
		return s.server.Shutdown(shutCtx)
	case err := <-errCh:
		return err
	}
}

// NewServiceWithConfig creates a Service driven by a typed Config, its
// image classifier sharing its result cache fleet-wide via redisCache
// (nil is handled the same way NewService's does).
func NewServiceWithConfig(cfg Config, log *logger.Logger, redisCache *redisstore.Store) *Service {
	return &Service{
		server: NewServerWithRedis(
			cfg.OnnxEndpoint,
			cfg.NSFWThreshold,
			cfg.ProfileThreshold,
			cfg.BotToken,
			cfg.MaxFileMB,
			":"+cfg.HTTPPort,
			log,
			redisCache,
		),
		log: log,
	}
}
