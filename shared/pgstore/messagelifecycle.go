// Package pgstore's messagelifecycle.go implements plan 015 §7's durable
// message-lifecycle repository (Phase D, items 1-3: migration, repository
// claim/complete/retry/cancel/expire, unique/idempotency + lease-recovery
// coverage) — infrastructure only this pass, mirroring
// actionexecutions.go's own explicit "no production call site yet"
// scoping exactly. Items 4-5 (wiring a real send's success into a
// receipt/job write, removing the production in-process timer fallback in
// action-worker's sendWarnMessage) are a separate, larger, live-hot-path
// follow-up — changing what actually deletes a message in production
// deserves its own careful, dedicated pass, not a bundled afterthought.
//
// telegram_message_receipts is a append-only record of one send;
// message_cleanup_jobs is the (possibly absent, when the resolved
// MessageLifetimePolicy was "keep") scheduled deletion derived from it —
// see migration 023_message_lifecycle.sql for the full schema/index
// rationale, including the deliberate BIGSERIAL-not-UUID deviation from
// §7's own literal suggestion.
package pgstore

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// MessageCleanupJobStatus is message_cleanup_jobs.status — §7.2's exact
// 8-value state machine.
type MessageCleanupJobStatus string

const (
	CleanupJobPending     MessageCleanupJobStatus = "pending"
	CleanupJobLeased      MessageCleanupJobStatus = "leased"
	CleanupJobSucceeded   MessageCleanupJobStatus = "succeeded"
	CleanupJobAlreadyGone MessageCleanupJobStatus = "already_gone"
	CleanupJobRetryable   MessageCleanupJobStatus = "retryable"
	CleanupJobFailed      MessageCleanupJobStatus = "failed"
	CleanupJobExpired     MessageCleanupJobStatus = "expired"
	CleanupJobCancelled   MessageCleanupJobStatus = "cancelled"
)

// TelegramMessageReceipt mirrors telegram_message_receipts.
type TelegramMessageReceipt struct {
	ID           int64
	ActionID     string
	ChatID       int64
	MessageID    int64
	SenderBotID  int64
	Surface      string
	SentAt       time.Time
	LifetimeMode string
	DeleteDueAt  *time.Time
	ThreadID     int64
	CreatedAt    time.Time
}

// MessageCleanupJob mirrors message_cleanup_jobs.
type MessageCleanupJob struct {
	ID             int64
	ReceiptID      int64
	ChatID         int64
	MessageID      int64
	SenderBotID    int64
	DueAt          time.Time
	DeadlineAt     time.Time
	NextAttemptAt  time.Time
	Status         MessageCleanupJobStatus
	LeaseOwner     string
	LeaseUntil     *time.Time
	AttemptCount   int
	LastErrorClass string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	CompletedAt    *time.Time
}

// CreateMessageReceipt inserts a receipt for a successful send, and — only
// when lifetimeMode calls for eventual deletion (deleteDueAt non-nil) —
// its paired cleanup job in the same transaction, so a receipt can never
// exist without its job when one is due, and vice versa. A duplicate
// ActionID (a redelivered ActionRequest whose send already produced a
// receipt) returns the existing receipt/job pair instead of erroring —
// §7's own "duplicate receipt یک job می‌سازد" (a duplicate receipt
// produces [at most] one job) acceptance criterion, satisfied via
// action_id's UNIQUE constraint plus an upsert-style read-back rather
// than letting the caller's retry logic see a raw constraint-violation
// error for an outcome that's actually fine.
func (s *Store) CreateMessageReceipt(ctx context.Context, receipt TelegramMessageReceipt, deadlineAfter time.Duration) (*TelegramMessageReceipt, *MessageCleanupJob, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	if existing, err := scanMessageReceipt(tx.QueryRowContext(ctx, `
		SELECT id, action_id, chat_id, message_id, sender_bot_id, surface, sent_at,
		       lifetime_mode, delete_due_at, thread_id, created_at
		FROM telegram_message_receipts WHERE action_id = $1
	`, receipt.ActionID)); err == nil {
		job, jobErr := scanMessageCleanupJob(tx.QueryRowContext(ctx, `
			SELECT id, receipt_id, chat_id, message_id, sender_bot_id, due_at, deadline_at,
			       next_attempt_at, status, lease_owner, lease_until, attempt_count,
			       last_error_class, created_at, updated_at, completed_at
			FROM message_cleanup_jobs WHERE receipt_id = $1
		`, existing.ID))
		if jobErr == sql.ErrNoRows {
			job = nil
			jobErr = nil
		}
		if jobErr != nil {
			return nil, nil, jobErr
		}
		if err := tx.Commit(); err != nil {
			return nil, nil, err
		}
		return existing, job, nil
	} else if err != sql.ErrNoRows {
		return nil, nil, err
	}

	var id int64
	var createdAt time.Time
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO telegram_message_receipts
			(action_id, chat_id, message_id, sender_bot_id, surface, sent_at, lifetime_mode, delete_due_at, thread_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())
		RETURNING id, created_at
	`, receipt.ActionID, receipt.ChatID, receipt.MessageID, receipt.SenderBotID, receipt.Surface,
		receipt.SentAt, receipt.LifetimeMode, receipt.DeleteDueAt, nullInt64(receipt.ThreadID),
	).Scan(&id, &createdAt); err != nil {
		return nil, nil, err
	}
	receipt.ID = id
	receipt.CreatedAt = createdAt

	var job *MessageCleanupJob
	if receipt.DeleteDueAt != nil {
		deadline := receipt.DeleteDueAt.Add(deadlineAfter)
		j := MessageCleanupJob{
			ReceiptID:     id,
			ChatID:        receipt.ChatID,
			MessageID:     receipt.MessageID,
			SenderBotID:   receipt.SenderBotID,
			DueAt:         *receipt.DeleteDueAt,
			DeadlineAt:    deadline,
			NextAttemptAt: *receipt.DeleteDueAt,
			Status:        CleanupJobPending,
		}
		var jobID int64
		var jCreatedAt, jUpdatedAt time.Time
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO message_cleanup_jobs
				(receipt_id, chat_id, message_id, sender_bot_id, due_at, deadline_at, next_attempt_at, status, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, 'pending', now(), now())
			RETURNING id, created_at, updated_at
		`, j.ReceiptID, j.ChatID, j.MessageID, j.SenderBotID, j.DueAt, j.DeadlineAt, j.NextAttemptAt,
		).Scan(&jobID, &jCreatedAt, &jUpdatedAt); err != nil {
			return nil, nil, err
		}
		j.ID = jobID
		j.CreatedAt = jCreatedAt
		j.UpdatedAt = jUpdatedAt
		job = &j
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return &receipt, job, nil
}

// CreateMessageReceiptBatch is the cross-message batching counterpart to
// CreateMessageReceipt (Lever 2 batching — see
// models.MessageReceiptRecordedEvent's own doc comment and the consumer at
// services/action-worker/actionworker/messagereceiptbatch.go), mirroring
// UpsertGroupMemberBatchMulti's exact per-row SAVEPOINT shape: all N
// receipts run inside a single *sql.Tx, one SAVEPOINT per row, so one row's
// failure (including the ordinary "row already exists" ON CONFLICT-free
// duplicate-ActionID case CreateMessageReceipt itself already handles by
// reading back the existing row — see that method's own doc comment) never
// sinks any other row in the same batch.
//
// Each element's ReceiptRequest.DeadlineAfter is applied per-row exactly
// like CreateMessageReceipt's own deadlineAfter parameter — carried
// per-request rather than as one shared parameter, since
// MessageReceiptRecordedEvent captures the producer's own config value at
// publish time (see that event's own doc comment for why).
//
// Returns (succeeded, nil) on a normal run, where succeeded[i] tells the
// caller whether requests[i] committed (Ack) or was rolled back to its
// savepoint (Nak — redelivery is always safe, see CreateMessageReceipt's
// own duplicate-ActionID handling). If err is non-nil (BeginTx/Commit
// failure, e.g. Postgres unreachable), succeeded is nil and the caller must
// treat every message in the batch as failed — Nak the whole batch.
func (s *Store) CreateMessageReceiptBatch(ctx context.Context, requests []MessageReceiptBatchRequest) ([]bool, error) {
	if len(requests) == 0 {
		return nil, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback() // no-op once Commit has succeeded below

	succeeded := make([]bool, len(requests))
	for i, req := range requests {
		savepoint := fmt.Sprintf("mr_batch_%d", i)
		if _, err := tx.ExecContext(ctx, "SAVEPOINT "+savepoint); err != nil {
			return nil, fmt.Errorf("savepoint %s: %w", savepoint, err)
		}

		if rowErr := createMessageReceiptRow(ctx, tx, req.Receipt, req.DeadlineAfter); rowErr != nil {
			s.log.Warn("message receipt batch: row failed, rolling back to its savepoint",
				logger.Error(rowErr), logger.Int64("chat_id", req.Receipt.ChatID), logger.Int64("message_id", req.Receipt.MessageID))
			if _, rbErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+savepoint); rbErr != nil {
				return nil, fmt.Errorf("rollback to savepoint %s after row error (%w): %w", savepoint, rowErr, rbErr)
			}
			succeeded[i] = false
			continue
		}

		if _, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT "+savepoint); err != nil {
			return nil, fmt.Errorf("release savepoint %s: %w", savepoint, err)
		}
		succeeded[i] = true
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return succeeded, nil
}

// MessageReceiptBatchRequest is one row for CreateMessageReceiptBatch —
// CreateMessageReceipt's own (receipt, deadlineAfter) argument pair, bundled
// into a single struct since a batch call takes many of them at once.
type MessageReceiptBatchRequest struct {
	Receipt       TelegramMessageReceipt
	DeadlineAfter time.Duration
}

// createMessageReceiptRow runs the exact same insert-or-read-back logic
// CreateMessageReceipt above uses for one row, against an already-open
// transaction (tx) rather than opening/committing its own — copied rather
// than shared via a common helper for the same reason
// UpsertGroupMemberBatchMulti's upsertGroupMemberRow doc comment gives:
// CreateMessageReceiptBatch's per-row SAVEPOINT semantics need each row's
// own statements to run inside the caller's transaction, not a fresh one.
func createMessageReceiptRow(ctx context.Context, tx *sql.Tx, receipt TelegramMessageReceipt, deadlineAfter time.Duration) error {
	if existing, err := scanMessageReceipt(tx.QueryRowContext(ctx, `
		SELECT id, action_id, chat_id, message_id, sender_bot_id, surface, sent_at,
		       lifetime_mode, delete_due_at, thread_id, created_at
		FROM telegram_message_receipts WHERE action_id = $1
	`, receipt.ActionID)); err == nil {
		// A duplicate ActionID (a redelivered event whose send already
		// produced a receipt) is not a row failure — it's the same
		// "at-most-one-job-per-duplicate-receipt" outcome
		// CreateMessageReceipt's own doc comment describes, just detected
		// here instead of by the caller. existing's own cleanup job (if
		// any) was already created by whichever call landed it first.
		_ = existing
		return nil
	} else if err != sql.ErrNoRows {
		return err
	}

	var id int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO telegram_message_receipts
			(action_id, chat_id, message_id, sender_bot_id, surface, sent_at, lifetime_mode, delete_due_at, thread_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())
		RETURNING id
	`, receipt.ActionID, receipt.ChatID, receipt.MessageID, receipt.SenderBotID, receipt.Surface,
		receipt.SentAt, receipt.LifetimeMode, receipt.DeleteDueAt, nullInt64(receipt.ThreadID),
	).Scan(&id); err != nil {
		return err
	}

	if receipt.DeleteDueAt != nil {
		deadline := receipt.DeleteDueAt.Add(deadlineAfter)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO message_cleanup_jobs
				(receipt_id, chat_id, message_id, sender_bot_id, due_at, deadline_at, next_attempt_at, status, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, 'pending', now(), now())
		`, id, receipt.ChatID, receipt.MessageID, receipt.SenderBotID, *receipt.DeleteDueAt, deadline, *receipt.DeleteDueAt); err != nil {
			return err
		}
	}
	return nil
}

// ClaimMessageCleanupJob implements §7.2's claim algorithm — the same
// shape as ClaimActionExecution (read-decide-write in one
// SELECT...FOR UPDATE transaction, so two concurrent claimers can never
// both believe they hold the lease): a 'pending'/'retryable' job, or a
// 'leased' job whose lease has expired, becomes 'leased' with a fresh
// lease and an incremented attempt_count; a terminal-state job
// (succeeded/already_gone/failed/expired/cancelled) or a job with a
// still-valid lease is returned unclaimed.
func (s *Store) ClaimMessageCleanupJob(ctx context.Context, id int64, leaseOwner string, leaseDuration time.Duration) (job *MessageCleanupJob, claimed bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()

	existing, err := scanMessageCleanupJob(tx.QueryRowContext(ctx, `
		SELECT id, receipt_id, chat_id, message_id, sender_bot_id, due_at, deadline_at,
		       next_attempt_at, status, lease_owner, lease_until, attempt_count,
		       last_error_class, created_at, updated_at, completed_at
		FROM message_cleanup_jobs WHERE id = $1 FOR UPDATE
	`, id))
	if err != nil {
		return nil, false, err
	}

	now := time.Now()
	switch existing.Status {
	case CleanupJobSucceeded, CleanupJobAlreadyGone, CleanupJobFailed, CleanupJobExpired, CleanupJobCancelled:
		return existing, false, nil
	case CleanupJobLeased:
		if existing.LeaseUntil != nil && existing.LeaseUntil.After(now) {
			return existing, false, nil
		}
	}

	lease := now.Add(leaseDuration)
	if _, err := tx.ExecContext(ctx, `
		UPDATE message_cleanup_jobs SET
			status = 'leased', lease_owner = $2, lease_until = $3,
			attempt_count = attempt_count + 1, updated_at = now()
		WHERE id = $1
	`, existing.ID, leaseOwner, lease); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	existing.Status = CleanupJobLeased
	existing.LeaseOwner = leaseOwner
	existing.LeaseUntil = &lease
	existing.AttemptCount++
	return existing, true, nil
}

// CompleteMessageCleanupJob is the terminal-success path — Telegram
// confirmed the message was deleted (or was already gone, a distinct but
// equally terminal outcome per §7.2's status enum).
func (s *Store) CompleteMessageCleanupJob(ctx context.Context, id int64, alreadyGone bool) error {
	status := CleanupJobSucceeded
	if alreadyGone {
		status = CleanupJobAlreadyGone
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE message_cleanup_jobs SET
			status = $2, lease_until = NULL, updated_at = now(), completed_at = now()
		WHERE id = $1
	`, id, status)
	return err
}

// RetryMessageCleanupJob releases the lease and schedules the next attempt
// — not terminal. nextAttemptAt lets the caller apply its own backoff.
func (s *Store) RetryMessageCleanupJob(ctx context.Context, id int64, nextAttemptAt time.Time, errClass string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE message_cleanup_jobs SET
			status = 'retryable', next_attempt_at = $2, last_error_class = $3,
			lease_until = NULL, updated_at = now()
		WHERE id = $1
	`, id, nextAttemptAt, nullString(errClass))
	return err
}

// FailMessageCleanupJob is terminal — every retry has been exhausted or
// the error is deterministic/non-retryable.
func (s *Store) FailMessageCleanupJob(ctx context.Context, id int64, errClass string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE message_cleanup_jobs SET
			status = 'failed', last_error_class = $2,
			lease_until = NULL, updated_at = now(), completed_at = now()
		WHERE id = $1
	`, id, nullString(errClass))
	return err
}

// ExpireMessageCleanupJob is terminal — deadline_at passed before the
// message was ever successfully deleted (or confirmed already gone). A
// distinct outcome from FailMessageCleanupJob: expiry is a time-budget
// decision the caller makes by comparing now() against deadline_at, not a
// Telegram-reported error class.
func (s *Store) ExpireMessageCleanupJob(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE message_cleanup_jobs SET
			status = 'expired', lease_until = NULL, updated_at = now(), completed_at = now()
		WHERE id = $1
	`, id)
	return err
}

// CancelMessageCleanupJob is terminal — an admin or policy change decided
// this message should no longer be auto-deleted after the job was already
// scheduled (e.g. a group's lifetime policy changed, or the message was
// pinned). Distinct from every other terminal state: this one was never
// attempted at all, or was abandoned mid-retry by a decision outside the
// job's own retry/expiry logic.
func (s *Store) CancelMessageCleanupJob(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE message_cleanup_jobs SET
			status = 'cancelled', lease_until = NULL, updated_at = now(), completed_at = now()
		WHERE id = $1
	`, id)
	return err
}

// ListDueMessageCleanupJobs returns up to limit pending/retryable jobs
// whose next_attempt_at has passed, oldest due_at first — the batch-claim
// query the idx_message_cleanup_jobs_claim partial index exists for.
func (s *Store) ListDueMessageCleanupJobs(ctx context.Context, now time.Time, limit int) ([]MessageCleanupJob, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, receipt_id, chat_id, message_id, sender_bot_id, due_at, deadline_at,
		       next_attempt_at, status, lease_owner, lease_until, attempt_count,
		       last_error_class, created_at, updated_at, completed_at
		FROM message_cleanup_jobs
		WHERE status IN ('pending', 'retryable') AND next_attempt_at <= $1
		ORDER BY due_at ASC
		LIMIT $2
	`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []MessageCleanupJob
	for rows.Next() {
		job, err := scanMessageCleanupJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, *job)
	}
	return jobs, rows.Err()
}

// ListExpiredLeasedMessageCleanupJobs finds 'leased' jobs whose lease has
// expired — a worker that claimed a job and then crashed/died before
// completing it. The idx_message_cleanup_jobs_lease_recovery partial
// index exists for exactly this query.
func (s *Store) ListExpiredLeasedMessageCleanupJobs(ctx context.Context, now time.Time, limit int) ([]MessageCleanupJob, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, receipt_id, chat_id, message_id, sender_bot_id, due_at, deadline_at,
		       next_attempt_at, status, lease_owner, lease_until, attempt_count,
		       last_error_class, created_at, updated_at, completed_at
		FROM message_cleanup_jobs
		WHERE status = 'leased' AND lease_until < $1
		ORDER BY lease_until ASC
		LIMIT $2
	`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []MessageCleanupJob
	for rows.Next() {
		job, err := scanMessageCleanupJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, *job)
	}
	return jobs, rows.Err()
}

// CleanupJobStats is plan 015 Phase E item 2's "shadow cleanup planner"
// measurement — planned/due/overdue projected counts, computed read-only
// from message_cleanup_jobs. No status is ever mutated here: Phase E's
// whole point is "resolve the policy and create the job, but don't
// execute the Telegram delete" (already true — nothing consumes this
// table yet, see actionworker/messagereceipt.go), so this is purely an
// observability query, not a second write path competing with Phase F's
// eventual real claim/execute consumer.
type CleanupJobStats struct {
	// Planned: due in the future — the policy has been resolved and a job
	// exists, exactly as designed, just not due yet.
	Planned int64
	// Due: due_at has passed but the job's deadline_at has not — this is
	// the volume a real consumer (Phase F) would be acting on right now,
	// projected without one existing.
	Due int64
	// Overdue: deadline_at has also passed with the job still 'pending' —
	// what would become CleanupJobExpired once something actually claims
	// and expires it (nothing does yet). A growing Overdue count with a
	// flat Due count is exactly the "no real consumer running" baseline
	// this whole phase is meant to make visible, not evidence of a bug.
	Overdue int64
}

func (s *Store) CleanupJobStats(ctx context.Context, now time.Time) (CleanupJobStats, error) {
	var stats CleanupJobStats
	err := s.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE due_at > $1) AS planned,
			COUNT(*) FILTER (WHERE due_at <= $1 AND deadline_at > $1) AS due,
			COUNT(*) FILTER (WHERE deadline_at <= $1) AS overdue
		FROM message_cleanup_jobs
		WHERE status = 'pending'
	`, now).Scan(&stats.Planned, &stats.Due, &stats.Overdue)
	return stats, err
}

func scanMessageReceipt(row interface{ Scan(dest ...any) error }) (*TelegramMessageReceipt, error) {
	var r TelegramMessageReceipt
	var deleteDueAt sql.NullTime
	var threadID sql.NullInt64
	if err := row.Scan(&r.ID, &r.ActionID, &r.ChatID, &r.MessageID, &r.SenderBotID, &r.Surface,
		&r.SentAt, &r.LifetimeMode, &deleteDueAt, &threadID, &r.CreatedAt); err != nil {
		return nil, err
	}
	if deleteDueAt.Valid {
		r.DeleteDueAt = &deleteDueAt.Time
	}
	if threadID.Valid {
		r.ThreadID = threadID.Int64
	}
	return &r, nil
}

func scanMessageCleanupJob(row interface{ Scan(dest ...any) error }) (*MessageCleanupJob, error) {
	var j MessageCleanupJob
	var leaseOwner, errClass sql.NullString
	var leaseUntil, completedAt sql.NullTime
	if err := row.Scan(&j.ID, &j.ReceiptID, &j.ChatID, &j.MessageID, &j.SenderBotID, &j.DueAt,
		&j.DeadlineAt, &j.NextAttemptAt, &j.Status, &leaseOwner, &leaseUntil, &j.AttemptCount,
		&errClass, &j.CreatedAt, &j.UpdatedAt, &completedAt); err != nil {
		return nil, err
	}
	if leaseOwner.Valid {
		j.LeaseOwner = leaseOwner.String
	}
	if errClass.Valid {
		j.LastErrorClass = errClass.String
	}
	if leaseUntil.Valid {
		j.LeaseUntil = &leaseUntil.Time
	}
	if completedAt.Valid {
		j.CompletedAt = &completedAt.Time
	}
	return &j, nil
}
