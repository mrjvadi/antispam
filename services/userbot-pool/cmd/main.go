package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/userbot-pool/userbotpool"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
)

func main() {
	bootstrap.Run("userbot-pool", func(ctx context.Context, inf bootstrap.Infra) error {
		svc := userbotpool.NewService(inf.Bots, inf.PG, inf.JS, inf.Pub, inf.Settings, inf.Log)
		return svc.Start(ctx)
	})
}
