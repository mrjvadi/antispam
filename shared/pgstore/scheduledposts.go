package pgstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// PostButton is one scheduled-post inline button — same "label|https://url"
// shape as groupsettings.TemplateButton, kept as its own type since pgstore
// must not import groupsettings (would create an import cycle: groupsettings
// already depends on nothing here, but the reverse dependency has no reason
// to exist either).
type PostButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// ScheduledPost mirrors scheduled_posts (plan 008 §11.1).
type ScheduledPost struct {
	ID             int64
	GroupID        int64
	CreatedBy      int64
	Text           string
	PhotoFileID    string
	Buttons        []PostButton
	RecurrenceSecs *int // nil = one-time
	Timezone       string
	NextRunAt      time.Time
	Status         string // active | paused | cancelled | completed | failed
	AutoDeleteSecs *int
	MaxAttempts    int
	AttemptCount   int
	LastRunAt      *time.Time
	LastResult     string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// CreateScheduledPost inserts a new post and returns its id.
func (s *Store) CreateScheduledPost(ctx context.Context, p ScheduledPost) (int64, error) {
	if err := s.UpsertGroup(ctx, p.GroupID, "", ""); err != nil {
		return 0, err
	}
	if p.CreatedBy != 0 {
		if err := s.UpsertUser(ctx, p.CreatedBy, "", "", "", false); err != nil {
			return 0, err
		}
	}
	var buttonsJSON []byte
	if len(p.Buttons) > 0 {
		buttonsJSON, _ = json.Marshal(p.Buttons)
	}
	var id int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO scheduled_posts (
			group_id, created_by, text, photo_file_id, buttons, recurrence_secs,
			timezone, next_run_at, status, auto_delete_secs, max_attempts
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'active', $9, $10)
		RETURNING id
	`, p.GroupID, nullInt64(p.CreatedBy), nullString(p.Text), nullString(p.PhotoFileID), nullRawJSON(buttonsJSON),
		p.RecurrenceSecs, p.Timezone, p.NextRunAt, p.AutoDeleteSecs, p.MaxAttempts).Scan(&id)
	return id, err
}

// nullRawJSON returns nil for an empty payload so a post with no buttons
// stores SQL NULL rather than an empty/invalid JSON value.
func nullRawJSON(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

func scanScheduledPost(row interface {
	Scan(dest ...any) error
}) (*ScheduledPost, error) {
	var p ScheduledPost
	var createdBy *int64
	var text, photoFileID, buttonsJSON, lastResult *string
	var lastRunAt *time.Time
	if err := row.Scan(
		&p.ID, &p.GroupID, &createdBy, &text, &photoFileID, &buttonsJSON,
		&p.RecurrenceSecs, &p.Timezone, &p.NextRunAt, &p.Status, &p.AutoDeleteSecs,
		&p.MaxAttempts, &p.AttemptCount, &lastRunAt, &lastResult, &p.CreatedAt, &p.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if createdBy != nil {
		p.CreatedBy = *createdBy
	}
	if text != nil {
		p.Text = *text
	}
	if photoFileID != nil {
		p.PhotoFileID = *photoFileID
	}
	if buttonsJSON != nil {
		// Previously discarded (2026-08-10 audit fix): this column is only
		// ever written by CreateScheduledPost's own json.Marshal, so a
		// genuine unmarshal failure here means real internal data
		// corruption — worth surfacing as a real error (this function
		// already returns one) rather than silently returning a post with
		// its buttons missing.
		if err := json.Unmarshal([]byte(*buttonsJSON), &p.Buttons); err != nil {
			return nil, fmt.Errorf("unmarshal scheduled post buttons: %w", err)
		}
	}
	if lastResult != nil {
		p.LastResult = *lastResult
	}
	p.LastRunAt = lastRunAt
	return &p, nil
}

const scheduledPostColumns = `
	id, group_id, created_by, text, photo_file_id, buttons, recurrence_secs,
	timezone, next_run_at, status, auto_delete_secs, max_attempts, attempt_count,
	last_run_at, last_result, created_at, updated_at
`

// GetScheduledPost returns nil, nil for an unknown id.
func (s *Store) GetScheduledPost(ctx context.Context, id int64) (*ScheduledPost, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+scheduledPostColumns+` FROM scheduled_posts WHERE id = $1`, id)
	p, err := scanScheduledPost(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return p, err
}

// ListScheduledPosts returns groupID's posts, most recently created first.
func (s *Store) ListScheduledPosts(ctx context.Context, groupID int64) ([]ScheduledPost, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+scheduledPostColumns+` FROM scheduled_posts
		WHERE group_id = $1 ORDER BY created_at DESC
	`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScheduledPost
	for rows.Next() {
		p, err := scanScheduledPost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// SetScheduledPostStatus is used by /pausepost, /resumepost, /cancelpost —
// a scheduled task that fires against a paused/cancelled post checks
// current status here (via GetScheduledPost) before sending anything.
func (s *Store) SetScheduledPostStatus(ctx context.Context, id int64, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE scheduled_posts SET status = $2, updated_at = now() WHERE id = $1`, id, status)
	return err
}

// RecordScheduledPostRunSuccess advances a post after a successful send —
// to nextRunAt/active for a recurring post, or to 'completed' when
// nextRunAt is nil (one-time). Resets attempt_count to 0 since this run
// succeeded.
func (s *Store) RecordScheduledPostRunSuccess(ctx context.Context, id int64, nextRunAt *time.Time) error {
	status := "completed"
	runAt := time.Now()
	if nextRunAt != nil {
		status = "active"
		runAt = *nextRunAt
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE scheduled_posts SET
			status = $2, next_run_at = $3, attempt_count = 0,
			last_run_at = now(), last_result = 'success', updated_at = now()
		WHERE id = $1
	`, id, status, runAt)
	return err
}

// RecordScheduledPostRunFailure increments attempt_count and either
// leaves the post active (a retry will be scheduled by the caller) or
// marks it 'failed' once maxAttempts is reached.
func (s *Store) RecordScheduledPostRunFailure(ctx context.Context, id int64, errMsg string, maxAttempts int) (attemptCount int, gaveUp bool, err error) {
	err = s.db.QueryRowContext(ctx, `
		UPDATE scheduled_posts SET
			attempt_count = attempt_count + 1, last_run_at = now(), last_result = $2, updated_at = now()
		WHERE id = $1
		RETURNING attempt_count
	`, id, nullString(errMsg)).Scan(&attemptCount)
	if err != nil {
		return 0, false, err
	}
	if attemptCount >= maxAttempts {
		gaveUp = true
		_, err = s.db.ExecContext(ctx, `UPDATE scheduled_posts SET status = 'failed', updated_at = now() WHERE id = $1`, id)
	}
	return attemptCount, gaveUp, err
}

// RecordScheduledPostRun appends one row to the execution history
// (plan 008 §11.1's "execution history").
func (s *Store) RecordScheduledPostRun(ctx context.Context, postID int64, status, errMsg string, messageID int64) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO scheduled_post_runs (post_id, run_at, status, error, message_id)
		VALUES ($1, now(), $2, $3, $4)
	`, postID, status, nullString(errMsg), nullInt64(messageID))
	return err
}
