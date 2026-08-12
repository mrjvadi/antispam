package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/nsfw-scanner/nsfwscanner"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

func main() {
	bootstrap.Run("nsfw-scanner", func(ctx context.Context, inf bootstrap.Infra) error {
		cfg, err := nsfwscanner.LoadConfig()
		if err != nil {
			inf.Log.Fatal("config", logger.Error(err))
		}
		inf.Log.Info("nsfw-scanner config loaded",
			logger.String("inference_url", cfg.InferenceURL),
			logger.Int("mute_seconds", cfg.MuteSeconds),
		)
		s := nsfwscanner.New(inf.JS, inf.Pub, inf.Mongo, inf.Settings, inf.DeadLetter, inf.Base.NATS, inf.Log)
		return s.Start(ctx)
	})
}
