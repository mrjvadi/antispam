package actionworker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// postButton/postKeyboard mirror pgstore.PostButton into Telegram's
// inline_keyboard JSON shape — one button per row, same layout convention
// already used for join-gate/choice keyboards elsewhere in this codebase.
type postButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}
type postKeyboard struct {
	InlineKeyboard [][]postButton `json:"inline_keyboard"`
}

func buildPostMarkup(buttons []pgstore.PostButton) string {
	if len(buttons) == 0 {
		return ""
	}
	rows := make([][]postButton, 0, len(buttons))
	for _, b := range buttons {
		rows = append(rows, []postButton{{Text: b.Text, URL: b.URL}})
	}
	out, _ := json.Marshal(postKeyboard{InlineKeyboard: rows})
	return string(out)
}

// handleScheduledPostTask is the durable-scheduler handler for
// models.TaskTypeScheduledPost (plan 008 §11.1). Checks the post's
// current status before sending — /pausepost or /cancelpost since this
// was scheduled turns this into a no-op rather than a wrongful send.
// Retries on failure up to the post's own MaxAttempts (a short fixed
// backoff, not exponential — scheduled content isn't time-critical enough
// to need one) before giving up and marking the post 'failed'. A
// recurring post reschedules itself for its next occurrence only after a
// successful send.
func (w *Worker) handleScheduledPostTask(ctx context.Context, payload []byte) error {
	var t models.ScheduledPostTask
	if err := json.Unmarshal(payload, &t); err != nil {
		return fmt.Errorf("unmarshal scheduled_post task: %w", err)
	}
	if w.pg == nil {
		return nil
	}
	post, err := w.pg.GetScheduledPost(ctx, t.PostID)
	if err != nil {
		return err
	}
	if post == nil || post.Status != "active" {
		return nil
	}

	candidates, err := w.candidateBotsFor(ctx, models.ActionRequest{GroupID: post.GroupID})
	if err != nil {
		return err
	}
	replyMarkup := buildPostMarkup(post.Buttons)

	var msgID int64
	var botID int64
	var sendErr error
	for _, candidate := range candidates {
		w.botsMu.RLock()
		client, ok := w.bots[candidate]
		w.botsMu.RUnlock()
		if !ok {
			continue
		}
		if post.PhotoFileID != "" {
			msgID, sendErr = client.sendPhotoResult(ctx, post.GroupID, post.PhotoFileID, post.Text, replyMarkup, 0)
		} else {
			msgID, sendErr = client.sendMessageWithMarkupResult(ctx, post.GroupID, post.Text, replyMarkup)
		}
		if sendErr == nil {
			botID = candidate
			break
		}
	}

	if sendErr != nil {
		_ = w.pg.RecordScheduledPostRun(ctx, t.PostID, "failed", sendErr.Error(), 0)
		attempts, gaveUp, err := w.pg.RecordScheduledPostRunFailure(ctx, t.PostID, sendErr.Error(), post.MaxAttempts)
		if err != nil {
			return err
		}
		if !gaveUp && w.scheduler != nil {
			// Fixed short backoff — see doc comment above.
			_ = w.scheduler.Schedule(ctx, models.TaskTypeScheduledPost, t, time.Now().Add(2*time.Minute))
			w.log.Warn("scheduled post send failed — retrying", logger.Int64("post_id", t.PostID), logger.Int64("attempt", int64(attempts)))
		}
		return sendErr
	}

	_ = w.pg.RecordScheduledPostRun(ctx, t.PostID, "success", "", msgID)

	var nextRunAt *time.Time
	if post.RecurrenceSecs != nil && *post.RecurrenceSecs > 0 {
		next := time.Now().Add(time.Duration(*post.RecurrenceSecs) * time.Second)
		nextRunAt = &next
	}
	if err := w.pg.RecordScheduledPostRunSuccess(ctx, t.PostID, nextRunAt); err != nil {
		w.log.Warn("scheduled post: failed to advance status", logger.Error(err))
	}
	if nextRunAt != nil && w.scheduler != nil {
		if err := w.scheduler.Schedule(ctx, models.TaskTypeScheduledPost, t, *nextRunAt); err != nil {
			w.log.Warn("scheduled post: failed to reschedule recurrence", logger.Error(err))
		}
	}

	if post.AutoDeleteSecs != nil && *post.AutoDeleteSecs > 0 && msgID != 0 && w.scheduler != nil {
		task := deleteMessageTask{BotID: botID, ChatID: post.GroupID, MessageID: msgID}
		runAt := time.Now().Add(time.Duration(*post.AutoDeleteSecs) * time.Second)
		if err := w.scheduler.Schedule(ctx, taskTypeDeleteMessage, task, runAt); err != nil {
			w.log.Warn("scheduled post: schedule auto-delete failed", logger.Error(err))
		}
	}
	return nil
}
