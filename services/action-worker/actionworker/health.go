package actionworker

import (
	"context"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// reportHealth pushes this instance's own pending queue depth (and a
// liveness heartbeat) to the Bot Registry every 5s — one of the Health
// Score factors prog.md §8 lists.
//
// Reports under w.instanceID, not bot ID alone (fixed 2026-09-07): under
// horizontal scaling, several action-worker instances can hold the same
// bot's token at once, each with its own independent w.pending count for
// it. Keying the Redis write by bot ID alone meant every instance's report
// blindly overwrote every other instance's, so the number
// botregistry.Store.CandidateActionBots actually selected on was never the
// true fleet-wide in-flight count for that bot — just whichever instance
// happened to report last. shared/redisstore.Store.ReportBotHealth now
// keys each instance's contribution separately (with a short TTL so a
// stopped instance's stale number ages out on its own) and
// GetBotHealth sums them back up on read.
func (w *Worker) reportHealth(ctx context.Context) {
	if w.registry == nil {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for botID, p := range w.pending {
				if err := w.registry.ReportHealth(ctx, w.instanceID, redisstore.BotHealth{
					BotID:        botID,
					PendingQueue: int(p.Load()),
				}); err != nil {
					w.log.Warn("report health failed", logger.Error(err), logger.Int64("bot_id", botID))
				}
			}
		}
	}
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}
