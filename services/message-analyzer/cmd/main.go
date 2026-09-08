package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

func main() {
	bootstrap.Run("message-analyzer", func(ctx context.Context, inf bootstrap.Infra) error {
		cfg := msganalyzer.LoadConfig()
		inf.Log.Info("message-analyzer config loaded",
			logger.Int("cross_group_threshold", cfg.CrossGroupThreshold),
			logger.Int("long_text_threshold", cfg.LongTextThreshold),
			logger.Int("flood_max_msgs", cfg.FloodMaxMsgs),
		)
		// Plan 091 phase 3 item 2 originally wrapped inf.Settings in a
		// short-TTL in-process cache here (groupsettings.LocalCache) — see
		// the identical comment in services/dispatcher/cmd/main.go for why
		// it was removed 2026-09-07 (redundant with the sliding-TTL Redis
		// cache-aside already inside inf.Settings.Get itself). inf.Settings
		// (*groupsettings.Store) already satisfies msganalyzer.New's
		// groupsettings.SettingsGetter parameter directly.
		az := msganalyzer.New(inf.JS, inf.Pub, inf.Redis, inf.Mongo, inf.PG, inf.Settings, inf.Base.NATS, inf.Log)
		return az.Start(ctx)
	})
}
