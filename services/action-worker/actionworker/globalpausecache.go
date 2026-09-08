package actionworker

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// globalpausecache.go adds a Redis cache-aside in front of
// pgstore.GetSystemFlag(ctx, pgstore.FlagGlobalAutomationPause) — checked
// by handle() on every single automated (RuleName != "") ActionRequest,
// across every horizontally-scaled action-worker instance, previously an
// uncached Postgres round trip each time for a value that only ever
// changes via an explicit /globalpause or /globalresume
// (cmdhandler/globaladmin.go, which calls
// shared/redisstore.ClearSystemFlagCache right after pgstore.SetSystemFlag
// so this never rides out the full TTL after an admin actually flips it).
//
// Kept in its own file rather than added inline in worker.go's handle():
// worker.go is being touched by other concurrent changes today (cursor
// state, health reporting) and this addition is deliberately a single
// surgical call-site swap there — see handle()'s own diff.
func (w *Worker) globalAutomationPaused(ctx context.Context) bool {
	if w.store != nil {
		if paused, found, err := w.store.GetSystemFlagCache(ctx, pgstore.FlagGlobalAutomationPause); err == nil && found {
			return paused
		}
	}
	if w.pg == nil {
		return false
	}
	paused, err := w.pg.GetSystemFlag(ctx, pgstore.FlagGlobalAutomationPause)
	if err != nil {
		// Fail open toward "not paused" — same contract handle() already
		// had before this cache existed (its own `err == nil && paused`
		// check), so a Postgres hiccup never itself becomes an unplanned
		// automation pause.
		return false
	}
	if w.store != nil {
		if err := w.store.SetSystemFlagCache(ctx, pgstore.FlagGlobalAutomationPause, paused); err != nil {
			w.log.Debug("global automation pause: cache write failed", logger.Error(err))
		}
	}
	return paused
}
