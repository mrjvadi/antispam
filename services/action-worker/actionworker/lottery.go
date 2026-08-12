package actionworker

import (
	"context"
	"encoding/json"
	"fmt"
	mathrand "math/rand"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// handleLotteryDrawTask is the durable-scheduler handler for
// models.TaskTypeLotteryDraw (plan 008 §14.2) — draws winners
// deterministically from the lottery's own stored seed and its entries
// (fetched in join order, always the same for a given lottery), so the
// result is reproducible/auditable from the row alone. A lottery already
// drawn or cancelled since this was scheduled (e.g. /cancellottery raced
// the natural end time) is a no-op.
func (w *Worker) handleLotteryDrawTask(ctx context.Context, payload []byte) error {
	var t models.LotteryDrawTask
	if err := json.Unmarshal(payload, &t); err != nil {
		return fmt.Errorf("unmarshal lottery_draw task: %w", err)
	}
	if w.pg == nil {
		return nil
	}
	lot, err := w.pg.GetLottery(ctx, t.LotteryID)
	if err != nil {
		return err
	}
	if lot == nil || lot.Status != "open" {
		return nil
	}

	entries, err := w.pg.ListLotteryEntries(ctx, t.LotteryID)
	if err != nil {
		return err
	}

	var winners []int64
	if len(entries) > 0 {
		winners = drawLotteryWinners(lot.Seed, entries, lot.WinnerCount)
	}
	if err := w.pg.RecordLotteryWinners(ctx, t.LotteryID, winners); err != nil {
		return err
	}

	text := lotteryResultText(t, lot.PrizeText, winners, len(entries))
	if text != "" {
		req := models.ActionRequest{GroupID: lot.GroupID, Action: models.ActionSendMessage, Reason: text}
		candidates, err := w.candidateBotsFor(ctx, req)
		if err == nil {
			for _, botID := range candidates {
				w.botsMu.RLock()
				client, ok := w.bots[botID]
				w.botsMu.RUnlock()
				if !ok {
					continue
				}
				if client.sendMessage(ctx, lot.GroupID, text) == nil {
					break
				}
			}
		}
	}
	return nil
}

// drawLotteryWinners shuffles entries deterministically from seed (a
// math/rand source seeded from the lottery's own crypto/rand-generated
// seed column, so the draw is reproducible from the stored row alone —
// plan 008 §14.2's "deterministic/auditable draw seed") and returns the
// first count.
func drawLotteryWinners(seed int64, entries []int64, count int) []int64 {
	rng := mathrand.New(mathrand.NewSource(seed))
	shuffled := append([]int64(nil), entries...)
	rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	if count > len(shuffled) {
		count = len(shuffled)
	}
	return shuffled[:count]
}

// lotteryResultText fills in the pre-localized templates the scheduling
// caller set on the task (see LotteryDrawTask's own doc comment) — no
// locale dependency here, same convention as EmergencyExpireTask.Text.
func lotteryResultText(t models.LotteryDrawTask, prize string, winners []int64, totalEntries int) string {
	if totalEntries == 0 {
		if t.EmptyTemplate == "" {
			return ""
		}
		return fmt.Sprintf(t.EmptyTemplate, prize)
	}
	if t.ResultTemplate == "" {
		return ""
	}
	names := make([]string, 0, len(winners))
	for _, w := range winners {
		names = append(names, strconv.FormatInt(w, 10))
	}
	return fmt.Sprintf(t.ResultTemplate, prize, strings.Join(names, ", "))
}

// resolveTimezone defaults to UTC for a group that never set one — mirrors
// the "nil/empty means system default" convention used throughout
// groupsettings.Settings.
func resolveTimezone(tz string) string {
	if tz == "" {
		return "UTC"
	}
	return tz
}
