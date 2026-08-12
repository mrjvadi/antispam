package actionworker

import (
	"context"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// reportHealth pushes pending queue depth (and a liveness heartbeat) to the
// Bot Registry every 5s — one of the Health Score factors prog.md §8 lists.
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
				if err := w.registry.ReportHealth(ctx, redisstore.BotHealth{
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
