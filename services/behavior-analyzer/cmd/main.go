package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/behavior-analyzer/behavioranalyzer"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
)

func main() {
	bootstrap.Run("behavior-analyzer", func(ctx context.Context, inf bootstrap.Infra) error {
		cfg := behavioranalyzer.LoadConfig()
		natsCfg := inf.Base.NATS
		natsCfg.AckWait = cfg.AckWait
		natsCfg.MaxDeliver = cfg.MaxDeliver
		natsCfg.MaxAckPending = cfg.MaxAckPending
		s := behavioranalyzer.New(inf.JS, inf.PG, natsCfg, inf.Log)
		return s.Start(ctx)
	})
}
