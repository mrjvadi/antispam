// Package cmdhandler's scheduledposts.go: /schedulepost, /listposts,
// /pausepost, /resumepost, /cancelpost (plan 008 §11.1). Firing reuses
// shared/scheduler.Store (already lease-based/crash-safe) via a new
// models.TaskTypeScheduledPost task handled by action-worker — no new
// scheduling mechanism.
package cmdhandler

import (
	"context"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// parseSchedulePostArgs splits "/schedulepost <delay> <text...>" or
// "/schedulepost every <interval> <text...>" into a delay/interval
// duration, whether it's recurring, and the remaining text+button lines
// (still in parseTemplateArgs' own "first line text, following
// label|https://url lines are buttons" shape).
func parseSchedulePostArgs(args string) (delay time.Duration, recurring bool, rest string, ok bool) {
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return 0, false, "", false
	}
	durToken := fields[0]
	if strings.EqualFold(fields[0], "every") {
		if len(fields) < 2 {
			return 0, false, "", false
		}
		recurring = true
		durToken = fields[1]
	}
	secs := parseDuration(strings.ToLower(durToken))
	if secs <= 0 {
		return 0, false, "", false
	}
	idx := strings.Index(args, durToken)
	rest = strings.TrimSpace(args[idx+len(durToken):])
	return time.Duration(secs) * time.Second, recurring, rest, true
}

func (h *Handler) handleSchedulePostCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	delay, recurring, rest, ok := parseSchedulePostArgs(event.Args)
	if !ok || h.pg == nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.schedulepost_usage"))
		return
	}

	text, buttons := parseTemplateArgs(rest)
	photoFileID := ""
	if event.ReplyPhotoFileID != "" {
		photoFileID = event.ReplyPhotoFileID
		if text == "" {
			text = event.ReplyCaption
		}
	}
	if text == "" && photoFileID == "" {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.schedulepost_usage"))
		return
	}

	pgButtons := make([]pgstore.PostButton, 0, len(buttons))
	for _, b := range buttons {
		pgButtons = append(pgButtons, pgstore.PostButton{Text: b.Text, URL: b.URL})
	}

	nextRun := time.Now().Add(delay)
	post := pgstore.ScheduledPost{
		GroupID: event.ChatID, CreatedBy: event.UserID, Text: text, PhotoFileID: photoFileID,
		Buttons: pgButtons, Timezone: "UTC", NextRunAt: nextRun, MaxAttempts: 3,
	}
	if recurring {
		secs := int(delay.Seconds())
		post.RecurrenceSecs = &secs
	}

	id, err := h.pg.CreateScheduledPost(ctx, post)
	if err != nil {
		h.log.Error("schedulepost: create failed", logger.Error(err))
		return
	}
	if h.sched != nil {
		if err := h.sched.Schedule(ctx, models.TaskTypeScheduledPost, models.ScheduledPostTask{PostID: id}, nextRun); err != nil {
			h.log.Warn("schedulepost: schedule failed", logger.Error(err))
		}
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.schedulepost_done", id, formatGroupDateTime(lang, nextRun)))
}

func (h *Handler) handleListPostsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	if h.pg == nil {
		return
	}
	posts, err := h.pg.ListScheduledPosts(ctx, event.ChatID)
	if err != nil || len(posts) == 0 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.listposts_empty"))
		return
	}
	lines := make([]string, 0, len(posts))
	for _, p := range posts {
		lines = append(lines, locale.T(lang, "cmd.listposts_line", p.ID, p.Status, formatGroupDateTime(lang, p.NextRunAt)))
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.listposts_header", strings.Join(lines, "\n")))
}

// resolveOwnedPost parses a numeric post id from args and confirms it
// belongs to event.ChatID — an admin of one group must never be able to
// pause/resume/cancel another group's post by guessing its id.
func (h *Handler) resolveOwnedPost(ctx context.Context, event models.CommandEvent) (*pgstore.ScheduledPost, bool) {
	id, err := commands.ParseInt(strings.TrimSpace(event.Args), 10, 64)
	if err != nil || h.pg == nil {
		return nil, false
	}
	post, err := h.pg.GetScheduledPost(ctx, id)
	if err != nil || post == nil || post.GroupID != event.ChatID {
		return nil, false
	}
	return post, true
}

func (h *Handler) handlePausePostCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	post, ok := h.resolveOwnedPost(ctx, event)
	if !ok {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.post_not_found"))
		return
	}
	if err := h.pg.SetScheduledPostStatus(ctx, post.ID, "paused"); err != nil {
		h.log.Error("pausepost: failed", logger.Error(err))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.pausepost_done", post.ID))
}

func (h *Handler) handleResumePostCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	post, ok := h.resolveOwnedPost(ctx, event)
	if !ok {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.post_not_found"))
		return
	}
	if err := h.pg.SetScheduledPostStatus(ctx, post.ID, "active"); err != nil {
		h.log.Error("resumepost: failed", logger.Error(err))
		return
	}
	// The original scheduled fire may already have happened while paused
	// (it would have no-op'd on the paused status) — reschedule against
	// the post's own next_run_at so resuming doesn't silently lose the run.
	if h.sched != nil {
		_ = h.sched.Schedule(ctx, models.TaskTypeScheduledPost, models.ScheduledPostTask{PostID: post.ID}, post.NextRunAt)
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.resumepost_done", post.ID))
}

func (h *Handler) handleCancelPostCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	post, ok := h.resolveOwnedPost(ctx, event)
	if !ok {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.post_not_found"))
		return
	}
	if err := h.pg.SetScheduledPostStatus(ctx, post.ID, "cancelled"); err != nil {
		h.log.Error("cancelpost: failed", logger.Error(err))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.cancelpost_done", post.ID))
}
