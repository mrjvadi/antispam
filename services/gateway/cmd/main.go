package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/gateway/gateway"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
)

func main() {
	bootstrap.Run("gateway", func(ctx context.Context, inf bootstrap.Infra) error {
		mgr := gateway.NewManager(inf.Pub, inf.PG, inf.Bots, inf.Log)
		return mgr.Start(ctx)
	})
}
