package nsfwmodel

import (
	"context"
	"errors"
	"net/http"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// Service implements the work.go Service interface.
type Service struct {
	server *Server
	log    *logger.Logger
}

func NewService(log *logger.Logger) *Service {
	return &Service{
		server: NewServer(
			sharedcfg.Env("ONNX_ENDPOINT", ""), // empty = heuristic only
			sharedcfg.Float("NSFW_THRESHOLD", 0.85),
			sharedcfg.Float("PROFILE_THRESHOLD", 0.80),
			sharedcfg.Env("BOT_TOKEN", ""),
			sharedcfg.Int("MAX_FILE_MB", 20),
			":"+sharedcfg.Env("NSFW_HTTP_PORT", "8001"),
			log,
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

// NewServiceWithConfig creates a Service driven by a typed Config.
func NewServiceWithConfig(cfg Config, log *logger.Logger) *Service {
	return &Service{
		server: NewServer(
			cfg.OnnxEndpoint,
			cfg.NSFWThreshold,
			cfg.ProfileThreshold,
			cfg.BotToken,
			cfg.MaxFileMB,
			":"+cfg.HTTPPort,
			log,
		),
		log: log,
	}
}
