package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/utility-market/utilitymarket"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

func main() {
	bootstrap.Run("utility-market", func(ctx context.Context, inf bootstrap.Infra) error {
		cfg := utilitymarket.LoadConfig()
		inf.Log.Info("utility-market config",
			logger.String("consumer", cfg.ConsumerName),
		)
		natsCfg := inf.Base.NATS
		natsCfg.AckWait = cfg.AckWait
		natsCfg.MaxDeliver = cfg.MaxDeliver
		natsCfg.MaxAckPending = cfg.MaxAckPending
		s := utilitymarket.New(inf.JS, inf.Pub, inf.Redis, inf.Settings, natsCfg, inf.Log)
		return s.Start(ctx)
	})
}
