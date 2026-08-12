// Package pgstore's actionexecutions.go implements plan 010 §9.1's action
// execution lifecycle state machine — infrastructure only this pass. No
// production call site (action-worker's handle()/execute()) is migrated to
// use this yet; the existing Redis SETNX claim
// (shared/redisstore.TryClaimActionIdempotency) remains the live
// idempotency mechanism. Wiring this in is deliberately a separate,
// dedicated follow-up: it changes the claim/retry/completion semantics of
// every action this codebase executes, and plan 010 §0C itself gates
// "adaptive mode" on this landing carefully reviewed, not rushed in
// alongside its own foundation.
package pgstore

import (
	"context"
	"database/sql"
	"time"
)

type ActionExecutionStatus string

const (
	ActionExecPending         ActionExecutionStatus = "pending"
	ActionExecExecuting       ActionExecutionStatus = "executing"
	ActionExecSucceeded       ActionExecutionStatus = "succeeded"
	ActionExecRetryable       ActionExecutionStatus = "retryable"
	ActionExecPermanentFailed ActionExecutionStatus = "permanent_failed"
	ActionExecUncertain       ActionExecutionStatus = "uncertain"
)

// ActionExecution mirrors action_executions (plan 010 §9.1).
type ActionExecution struct {
	ID                  int64
	IdempotencyKey      string
	Status              ActionExecutionStatus
	OwnerInstance       string
	LeaseUntil          *time.Time
	AttemptCount        int
	SelectedBotID       int64
	TelegramResultClass string
	LastErrorClass      string
	CreatedAt           time.Time
	UpdatedAt           time.Time
	CompletedAt         *time.Time
}

// ClaimActionExecution implements plan 010 §9.1's claim algorithm:
//  1. No existing row -> insert as 'executing', attempt 1 -> claimed.
//  2. 'succeeded'/'permanent_failed' -> returned as-is, not claimed; the
//     caller acks without re-running any side effect.
//  3. 'executing' with a still-valid lease -> returned as-is, not claimed;
//     the caller should Nak-with-delay rather than run a concurrent attempt.
//  4. 'pending'/'retryable', or 'executing' with an expired lease -> atomic
//     claim: status becomes 'executing', attempt_count increments, a fresh
//     lease is set -> claimed.
//
// The whole read-decide-write sequence runs inside one transaction with
// `SELECT ... FOR UPDATE`, so two concurrent claimers for the same
// idempotency_key can never both believe they own the lease.
func (s *Store) ClaimActionExecution(ctx context.Context, idempotencyKey, ownerInstance string, leaseDuration time.Duration) (exec *ActionExecution, claimed bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()

	now := time.Now()
	existing, err := scanActionExecution(tx.QueryRowContext(ctx, `
		SELECT id, idempotency_key, status, owner_instance, lease_until, attempt_count,
		       selected_bot_id, telegram_result_class, last_error_class, created_at, updated_at, completed_at
		FROM action_executions WHERE idempotency_key = $1 FOR UPDATE
	`, idempotencyKey))

	if err == sql.ErrNoRows {
		lease := now.Add(leaseDuration)
		var id int64
		var createdAt, updatedAt time.Time
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO action_executions (idempotency_key, status, owner_instance, lease_until, attempt_count, created_at, updated_at)
			VALUES ($1, 'executing', $2, $3, 1, now(), now())
			RETURNING id, created_at, updated_at
		`, idempotencyKey, ownerInstance, lease).Scan(&id, &createdAt, &updatedAt); err != nil {
			return nil, false, err
		}
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		return &ActionExecution{
			ID: id, IdempotencyKey: idempotencyKey, Status: ActionExecExecuting,
			OwnerInstance: ownerInstance, LeaseUntil: &lease, AttemptCount: 1,
			CreatedAt: createdAt, UpdatedAt: updatedAt,
		}, true, nil
	}
	if err != nil {
		return nil, false, err
	}

	switch existing.Status {
	case ActionExecSucceeded, ActionExecPermanentFailed:
		return existing, false, nil
	case ActionExecExecuting:
		if existing.LeaseUntil != nil && existing.LeaseUntil.After(now) {
			return existing, false, nil
		}
	}

	lease := now.Add(leaseDuration)
	if _, err := tx.ExecContext(ctx, `
		UPDATE action_executions SET
			status = 'executing', owner_instance = $2, lease_until = $3,
			attempt_count = attempt_count + 1, updated_at = now()
		WHERE id = $1
	`, existing.ID, ownerInstance, lease); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	existing.Status = ActionExecExecuting
	existing.OwnerInstance = ownerInstance
	existing.LeaseUntil = &lease
	existing.AttemptCount++
	return existing, true, nil
}

// MarkActionSucceeded is a terminal, stable state — a redelivered claim
// against this idempotency_key becomes a no-op forever after.
func (s *Store) MarkActionSucceeded(ctx context.Context, id, selectedBotID int64, resultClass string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE action_executions SET
			status = 'succeeded', selected_bot_id = $2, telegram_result_class = $3,
			lease_until = NULL, updated_at = now(), completed_at = now()
		WHERE id = $1
	`, id, nullInt64(selectedBotID), nullString(resultClass))
	return err
}

// MarkActionRetryable releases the lease so the next claim (after a
// NakWithDelay) can retry — not a terminal state.
func (s *Store) MarkActionRetryable(ctx context.Context, id int64, errClass string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE action_executions SET
			status = 'retryable', last_error_class = $2, lease_until = NULL, updated_at = now()
		WHERE id = $1
	`, id, nullString(errClass))
	return err
}

// MarkActionPermanentFailed is terminal — the caller should also write a
// DLQ/audit entry (this method only owns the state machine's own status).
func (s *Store) MarkActionPermanentFailed(ctx context.Context, id int64, errClass string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE action_executions SET
			status = 'permanent_failed', last_error_class = $2,
			lease_until = NULL, updated_at = now(), completed_at = now()
		WHERE id = $1
	`, id, nullString(errClass))
	return err
}

// MarkActionUncertain records that the Telegram call's outcome couldn't be
// classified (e.g. a network timeout with no response) — plan 010 §9.1
// explicitly forbids blind retry from this state for non-idempotent side
// effects like SendMessage; a human/automated reconciliation pass, not
// built this pass, is the intended next step.
func (s *Store) MarkActionUncertain(ctx context.Context, id int64, errClass string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE action_executions SET
			status = 'uncertain', last_error_class = $2, lease_until = NULL, updated_at = now()
		WHERE id = $1
	`, id, nullString(errClass))
	return err
}

func (s *Store) GetActionExecution(ctx context.Context, idempotencyKey string) (*ActionExecution, error) {
	exec, err := scanActionExecution(s.db.QueryRowContext(ctx, `
		SELECT id, idempotency_key, status, owner_instance, lease_until, attempt_count,
		       selected_bot_id, telegram_result_class, last_error_class, created_at, updated_at, completed_at
		FROM action_executions WHERE idempotency_key = $1
	`, idempotencyKey))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return exec, err
}

func scanActionExecution(row interface{ Scan(dest ...any) error }) (*ActionExecution, error) {
	var e ActionExecution
	var ownerInstance, resultClass, errClass sql.NullString
	var selectedBotID sql.NullInt64
	var leaseUntil, completedAt sql.NullTime
	if err := row.Scan(&e.ID, &e.IdempotencyKey, &e.Status, &ownerInstance, &leaseUntil, &e.AttemptCount,
		&selectedBotID, &resultClass, &errClass, &e.CreatedAt, &e.UpdatedAt, &completedAt); err != nil {
		return nil, err
	}
	if ownerInstance.Valid {
		e.OwnerInstance = ownerInstance.String
	}
	if resultClass.Valid {
		e.TelegramResultClass = resultClass.String
	}
	if errClass.Valid {
		e.LastErrorClass = errClass.String
	}
	if selectedBotID.Valid {
		e.SelectedBotID = selectedBotID.Int64
	}
	if leaseUntil.Valid {
		e.LeaseUntil = &leaseUntil.Time
	}
	if completedAt.Valid {
		e.CompletedAt = &completedAt.Time
	}
	return &e, nil
}
