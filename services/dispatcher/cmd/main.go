package main

import (
	"context"

	"github.com/mrjvadi/antispamV2/services/dispatcher/dispatcher"
	"github.com/mrjvadi/antispamV2/shared/bootstrap"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

func main() {
	bootstrap.Run("dispatcher", func(ctx context.Context, inf bootstrap.Infra) error {
		cfg := dispatcher.LoadConfig()
		inf.Log.Info("dispatcher config",
			logger.String("consumer", cfg.ConsumerName),
			logger.Int("max_ack_pending", cfg.MaxAckPending),
		)
		natsCfg := inf.Base.NATS
		natsCfg.AckWait = cfg.AckWait
		natsCfg.MaxDeliver = cfg.MaxDeliver
		natsCfg.MaxAckPending = cfg.MaxAckPending
		// Plan 091 phase 3 item 2 originally wrapped inf.Settings in a
		// short-TTL in-process cache here (groupsettings.LocalCache) to
		// smooth over a worker-pool burst of messages in the same busy
		// group. Removed 2026-09-07: LocalCache was flagged as a
		// process-local-state violation and, once traced through, turned
		// out to be redundant anyway — inf.Settings.Get already does a
		// single Redis round trip via a sliding-TTL cache-aside
		// (redisstore.GetRawGroupSettings/SetRawGroupSettings), so a second
		// cache in front of it would only add a redundant network hop, not
		// remove one. inf.Settings (*groupsettings.Store) already satisfies
		// dispatcher.New's groupsettings.SettingsGetter parameter directly.
		d := dispatcher.New(inf.JS, inf.Pub, inf.Redis, inf.PG, inf.Settings, natsCfg, inf.Log)
		return d.Start(ctx)
	})
}
