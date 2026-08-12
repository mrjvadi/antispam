package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

func main() {
	bootstrap.Run("message-analyzer", func(ctx context.Context, inf bootstrap.Infra) error {
		cfg := msganalyzer.LoadConfig()
		inf.Log.Info("message-analyzer config loaded",
			logger.Int("cross_group_threshold", cfg.CrossGroupThreshold),
			logger.Int("long_text_threshold", cfg.LongTextThreshold),
			logger.Int("flood_max_msgs", cfg.FloodMaxMsgs),
		)
		az := msganalyzer.New(inf.JS, inf.Pub, inf.Redis, inf.Mongo, inf.PG, inf.Settings, inf.Base.NATS, inf.Log)
		return az.Start(ctx)
	})
}
