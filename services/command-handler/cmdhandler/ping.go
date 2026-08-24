// Package cmdhandler's ping.go: /ping — a super-admin-only, DM-only
// latency diagnostic (2026-08-16, direct user request: "وقتی ادمین اصلی
// ربات ping بزنه ارسال و دریافت و پردازش رو کامل براساس ثانیه بهش بده" —
// when the bot's main admin sends ping, give them full send/receive/
// processing latency in seconds). Three legs, each measured by whichever
// component is actually in a position to measure it honestly:
//   - دریافت (receive): command-handler measures elapsed time between the
//     Telegram message's own timestamp (event.Date) and the moment this
//     handler runs — captures network + gateway + dispatcher + NATS transit.
//   - پردازش (processing): command-handler measures its own handling time
//     for this command specifically.
//   - ارسال (send): only action-worker can measure this — it's the
//     component that actually calls Telegram's sendMessage — so
//     command-handler passes its own two measurements through on the
//     ActionRequest and action-worker's ActionPing case (worker.go)
//     completes the picture and edits the placeholder message with the
//     final combined text.
package cmdhandler

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/models"
)

func (h *Handler) handlePingCommand(ctx context.Context, event models.CommandEvent) {
	receivedAt := time.Now()
	// max(...,0): clock skew between this host and whichever host stamped
	// event.Date must never surface as a negative latency.
	receiveLatency := max(receivedAt.Sub(time.Unix(event.Date, 0)), 0)

	botID, has := resolveBotIDFromLabel(event.BotLabel)
	if !has {
		return
	}
	// Public since 2026-08-22, at user request: "پینگ و ربات برای همه". It
	// was super-admin-only, which made the one command anybody would reach
	// for to check whether the bot is alive answer only the bot's owner.
	// The group's own «قفل دستورات عمومی» is what takes it away again.
	if !h.publicCommandAllowed(ctx, event) {
		h.cleanupCommandMessage(ctx, event)
		return
	}

	req := models.ActionRequest{
		GroupID:             event.ChatID,
		Action:              models.ActionPing,
		BotID:               botID,
		PingDetailed:        h.isRootSuperAdmin(event.UserID),
		ReceiveLatencyUS:    receiveLatency.Microseconds(),
		QueueLatencyUS:      queueLatencyUS(event.DispatchedAtUS, receivedAt),
		ProcessingLatencyUS: time.Since(receivedAt).Microseconds(),
	}
	h.publishBestEffort(ctx, req.ActionSubject(), req)
}

// queueLatencyUS is dispatcher → here, in microseconds.
//
// Returns 0 when the event carries no stamp (an older producer, or a
// synthetic event in a test) rather than a nonsense value derived from the
// zero time — a missing measurement should read as absent, not as forty
// years of latency.
func queueLatencyUS(dispatchedAtUS int64, arrived time.Time) int64 {
	if dispatchedAtUS <= 0 {
		return 0
	}
	d := arrived.UnixMicro() - dispatchedAtUS
	if d < 0 {
		// Both readings come from the same host, so this should not happen;
		// if it somehow does, report zero rather than a negative duration.
		return 0
	}
	return d
}
