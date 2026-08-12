package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/locale-service/localesvc"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
)

func main() {
	bootstrap.Run("locale-service", func(ctx context.Context, inf bootstrap.Infra) error {
		s := localesvc.New(inf.JS, inf.Log)
		return s.Start(ctx)
	})
}
