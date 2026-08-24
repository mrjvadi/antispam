// Package cmdhandler's lottery.go: /lottery, /joinlottery, /endlottery,
// /cancellottery (plan 008 §14.2). Join is command-based ("/joinlottery
// <id>"), not an inline button — a button would need new dispatcher
// callback-data parsing, a new NATS subject, and a new consumer purely
// for this optional P3 feature; reusing the existing plain-command path
// needs none of that. Flagged as a scope decision, not a silent shortcut.
package cmdhandler

import (
	"context"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// parseLotteryArgs: "/lottery <duration> <winner_count> <prize text>".
func parseLotteryArgs(args string) (duration time.Duration, winnerCount int, prize string, ok bool) {
	fields := strings.SplitN(strings.TrimSpace(args), " ", 3)
	if len(fields) < 3 {
		return 0, 0, "", false
	}
	secs := parseDuration(strings.ToLower(fields[0]))
	if secs <= 0 {
		return 0, 0, "", false
	}
	n, err := commands.Atoi(fields[1])
	if err != nil || n <= 0 {
		return 0, 0, "", false
	}
	prize = strings.TrimSpace(fields[2])
	if prize == "" {
		return 0, 0, "", false
	}
	return time.Duration(secs) * time.Second, n, prize, true
}

func (h *Handler) handleLotteryCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	duration, winnerCount, prize, ok := parseLotteryArgs(event.Args)
	if !ok || h.pg == nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.lottery_usage"))
		return
	}
	endsAt := time.Now().Add(duration)
	id, err := h.pg.CreateLottery(ctx, event.ChatID, event.UserID, prize, winnerCount, &endsAt)
	if err != nil {
		h.log.Error("lottery: create failed", logger.Error(err))
		return
	}
	if h.sched != nil {
		task := models.LotteryDrawTask{
			LotteryID:      id,
			ResultTemplate: locale.TPlain(lang, "cmd.lottery_result_template"),
			EmptyTemplate:  locale.TPlain(lang, "cmd.lottery_result_empty"),
		}
		if err := h.sched.Schedule(ctx, models.TaskTypeLotteryDraw, task, endsAt); err != nil {
			h.log.Warn("lottery: schedule draw failed", logger.Error(err))
		}
	}
	text := locale.T(lang, "cmd.lottery_started", id, prize, winnerCount, formatGroupDateTime(lang, endsAt))
	req := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text}
	h.publishBestEffort(ctx, req.ActionSubject(), req)
	h.cleanupCommandMessage(ctx, event)
}

func (h *Handler) handleJoinLotteryCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	id, err := commands.ParseInt(strings.TrimSpace(event.Args), 10, 64)
	if err != nil || h.pg == nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.joinlottery_usage"))
		return
	}
	lot, err := h.pg.GetLottery(ctx, id)
	if err != nil || lot == nil || lot.GroupID != event.ChatID || lot.Status != "open" {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.lottery_not_found"))
		return
	}
	joined, err := h.pg.JoinLottery(ctx, id, event.UserID)
	if err != nil {
		h.log.Error("joinlottery: failed", logger.Error(err))
		return
	}
	if !joined {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.joinlottery_already"))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.joinlottery_done", id))
}

// resolveOwnedLottery mirrors resolveOwnedPost — an admin of one group
// must never end/cancel another group's lottery by guessing its id.
func (h *Handler) resolveOwnedLottery(ctx context.Context, event models.CommandEvent) (int64, bool) {
	id, err := commands.ParseInt(strings.TrimSpace(event.Args), 10, 64)
	if err != nil || h.pg == nil {
		return 0, false
	}
	lot, err := h.pg.GetLottery(ctx, id)
	if err != nil || lot == nil || lot.GroupID != event.ChatID {
		return 0, false
	}
	return id, true
}

func (h *Handler) handleEndLotteryCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	id, ok := h.resolveOwnedLottery(ctx, event)
	if !ok {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.lottery_not_found"))
		return
	}
	if h.sched != nil {
		task := models.LotteryDrawTask{
			LotteryID:      id,
			ResultTemplate: locale.TPlain(lang, "cmd.lottery_result_template"),
			EmptyTemplate:  locale.TPlain(lang, "cmd.lottery_result_empty"),
		}
		if err := h.sched.Schedule(ctx, models.TaskTypeLotteryDraw, task, time.Now()); err != nil {
			h.log.Warn("endlottery: schedule failed", logger.Error(err))
			return
		}
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.endlottery_done", id))
}

func (h *Handler) handleCancelLotteryCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	id, ok := h.resolveOwnedLottery(ctx, event)
	if !ok {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.lottery_not_found"))
		return
	}
	if err := h.pg.SetLotteryStatus(ctx, id, "cancelled"); err != nil {
		h.log.Error("cancellottery: failed", logger.Error(err))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.cancellottery_done", id))
}
