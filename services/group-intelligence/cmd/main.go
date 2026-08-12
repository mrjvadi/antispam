package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/group-intelligence/giservice"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

func main() {
	bootstrap.Run("group-intelligence", func(ctx context.Context, inf bootstrap.Infra) error {
		cfg, err := giservice.LoadConfig()
		if err != nil {
			// §18 Phase C item 5: fail fast with a clear error at startup
			// rather than a confusing runtime failure later (e.g. every
			// single event silently failing GIObserveEventInput.validate()
			// with a generic "hmac key is required" error, buried in
			// per-event warn logs instead of stopping the process).
			inf.Log.Fatal("group-intelligence config invalid", logger.Error(err))
		}
		inf.Log.Info("group-intelligence config loaded",
			logger.String("consumer", cfg.ConsumerName),
			logger.Duration("window_bucket_size", cfg.WindowBucketSize),
			logger.Duration("bucket_ttl", cfg.BucketTTL),
			logger.Int("per_user_cap", int(cfg.PerUserCap)),
		)
		s := giservice.New(inf.JS, inf.Redis, inf.Bots, cfg, inf.Base.NATS, inf.Log)
		return s.Start(ctx)
	})
}
