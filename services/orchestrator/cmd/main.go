package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/orchestrator/orchestratorsvc"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
)

func main() {
	bootstrap.Run("orchestrator", func(ctx context.Context, inf bootstrap.Infra) error {
		svc, err := orchestratorsvc.NewService(inf.JS, inf.Log)
		if err != nil {
			return err
		}
		return svc.Start(ctx)
	})
}
