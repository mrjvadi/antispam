package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/userbot-login/loginsvc"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
)

func main() {
	bootstrap.Run("userbot-login", func(ctx context.Context, inf bootstrap.Infra) error {
		svc := loginsvc.NewLoginService(inf.PG, inf.JS, inf.Pub, inf.Log)
		return svc.Start(ctx)
	})
}
