package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/sybil-detection/sybil"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

func main() {
	bootstrap.Run("sybil-detection", func(ctx context.Context, inf bootstrap.Infra) error {
		cfg := sybil.LoadConfig()
		inf.Log.Info("sybil-detection config loaded",
			logger.Int("raid_threshold", cfg.RaidThreshold),
			logger.String("raid_window", cfg.RaidWindow.String()),
			logger.String("lock_duration", cfg.LockDuration.String()),
		)
		d := sybil.New(inf.JS, inf.Pub, inf.Redis, inf.Scheduler, inf.PG, inf.Base.NATS, inf.Log, sybil.WithSettings(inf.Settings))
		return d.Start(ctx)
	})
}
