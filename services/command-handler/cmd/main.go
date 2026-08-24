package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/command-handler/cmdhandler"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

func main() {
	bootstrap.Run("command-handler", func(ctx context.Context, inf bootstrap.Infra) error {
		cfg := cmdhandler.LoadConfig()
		inf.Log.Info("command-handler config",
			logger.String("consumer", cfg.ConsumerName),
			logger.Int("default_warn_limit", cfg.DefaultWarnLimit),
		)
		natsCfg := inf.Base.NATS
		natsCfg.AckWait = cfg.AckWait
		natsCfg.MaxDeliver = cfg.MaxDeliver
		natsCfg.MaxAckPending = cfg.MaxAckPending
		h := cmdhandler.New(inf.JS, inf.Pub, inf.Redis, inf.PG, inf.Mongo, inf.Settings, inf.Features, inf.Bots, inf.DeadLetter, inf.Scheduler, natsCfg, inf.Log)
		return h.Start(ctx)
	})
}
