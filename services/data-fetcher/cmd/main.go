package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/data-fetcher/datafetcher"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

func main() {
	bootstrap.Run("data-fetcher", func(ctx context.Context, inf bootstrap.Infra) error {
		cfg, err := datafetcher.LoadConfig()
		if err != nil {
			inf.Log.Fatal("config", logger.Error(err))
		}
		inf.Log.Info("data-fetcher config loaded",
			logger.Int("symbols_count", len(cfg.Symbols)),
			logger.String("binance_interval", cfg.BinanceInterval.String()),
		)
		f := datafetcher.New(inf.Pub, inf.Redis, inf.Log)
		return f.Start(ctx)
	})
}
