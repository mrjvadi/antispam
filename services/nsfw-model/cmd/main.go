package main

import (
	"context"

	nsfwmodel "github.com/mrjvadi/antispamV2/services/nsfw-model/nsfwmodel"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

func main() {
	bootstrap.Run("nsfw-model", func(ctx context.Context, inf bootstrap.Infra) error {
		cfg, err := nsfwmodel.LoadConfig()
		if err != nil {
			inf.Log.Fatal("config", logger.Error(err))
		}
		inf.Log.Info("nsfw-model config loaded",
			logger.String("http_port", cfg.HTTPPort),
			logger.Float64("nsfw_threshold", cfg.NSFWThreshold),
			logger.Int("max_file_mb", cfg.MaxFileMB),
		)
		svc := nsfwmodel.NewService(inf.Log, inf.Redis)
		return svc.Start(ctx)
	})
}
