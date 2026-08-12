package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/action-worker/actionworker"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

func main() {
	bootstrap.Run("action-worker", func(ctx context.Context, inf bootstrap.Infra) error {
		cfg, err := actionworker.LoadConfig()
		if err != nil {
			inf.Log.Fatal("config", logger.Error(err))
		}
		inf.Log.Info("action-worker config loaded",
			logger.Int("bot_count", len(cfg.BotTokens)),
			logger.String("consumer", cfg.ConsumerName),
			logger.String("api_timeout", cfg.APITimeout.String()),
		)
		w := actionworker.New(inf.JS, inf.Pub, inf.Redis, inf.PG, inf.Settings, inf.Bots, inf.DeadLetter, inf.Scheduler, inf.Base.NATS, inf.Log)
		return w.Start(ctx)
	})
}
