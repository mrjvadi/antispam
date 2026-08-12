package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/events-manager/eventsmanager"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

func main() {
	bootstrap.Run("events-manager", func(ctx context.Context, inf bootstrap.Infra) error {
		cfg := eventsmanager.LoadConfig()
		inf.Log.Info("events-manager config loaded",
			logger.Bool("welcome_new_members", cfg.WelcomeNewMembers),
			logger.Bool("kick_unknown_bots", cfg.KickUnknownBots),
		)
		m := eventsmanager.New(inf.JS, inf.Pub, inf.Redis, inf.PG, inf.Settings, inf.Bots, inf.Scheduler, inf.Base.NATS, inf.Log)
		return m.Start(ctx)
	})
}
