package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/learning-worker/learningworker"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
)

func main() {
	bootstrap.Run("learning-worker", func(ctx context.Context, inf bootstrap.Infra) error {
		return learningworker.New(inf.PG, inf.Settings, inf.Log).Start(ctx)
	})
}
