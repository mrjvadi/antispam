package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// TestClaimActionExecution covers plan 010 §9.1's claim algorithm —
// infrastructure-only this pass (see actionexecutions.go's own doc
// comment: no production call site uses this yet).
func TestClaimActionExecution(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	if err := pg.Ping(context.Background()); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}

	ctx := context.Background()
	key := "test:action-executions:ban:-100900000099:937281699"
	t.Cleanup(func() {
		db := rawPG(t)
		_, _ = db.ExecContext(ctx, `DELETE FROM action_executions WHERE idempotency_key = $1`, key)
	})

	// 1. First claim on a brand-new key succeeds, attempt 1.
	exec, claimed, err := pg.ClaimActionExecution(ctx, key, "worker-a", time.Minute)
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if !claimed || exec.Status != pgstore.ActionExecExecuting || exec.AttemptCount != 1 {
		t.Fatalf("first claim: got claimed=%v status=%s attempt=%d, want claimed=true executing 1",
			claimed, exec.Status, exec.AttemptCount)
	}

	// 2. A second claim attempt while the lease is still valid must NOT be
	// claimed — a concurrent worker should Nak-with-delay, not run a
	// second concurrent Telegram call for the same idempotency key.
	exec2, claimed2, err := pg.ClaimActionExecution(ctx, key, "worker-b", time.Minute)
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if claimed2 {
		t.Fatal("second claim: must not succeed while the first worker's lease is still valid")
	}
	if exec2.OwnerInstance != "worker-a" {
		t.Fatalf("second claim: owner = %q, want worker-a (unchanged)", exec2.OwnerInstance)
	}

	// 3. Mark succeeded — terminal. A later claim attempt must report the
	// row as already succeeded, still not claimed (no re-run).
	if err := pg.MarkActionSucceeded(ctx, exec.ID, 123, "ok"); err != nil {
		t.Fatalf("mark succeeded: %v", err)
	}
	exec3, claimed3, err := pg.ClaimActionExecution(ctx, key, "worker-c", time.Minute)
	if err != nil {
		t.Fatalf("claim after succeeded: %v", err)
	}
	if claimed3 || exec3.Status != pgstore.ActionExecSucceeded {
		t.Fatalf("claim after succeeded: got claimed=%v status=%s, want claimed=false succeeded", claimed3, exec3.Status)
	}

	// 4. A retryable execution's lease is cleared, so a fresh claim by any
	// worker succeeds again with an incremented attempt count.
	key2 := key + ":retry"
	t.Cleanup(func() {
		db := rawPG(t)
		_, _ = db.ExecContext(ctx, `DELETE FROM action_executions WHERE idempotency_key = $1`, key2)
	})
	e, _, err := pg.ClaimActionExecution(ctx, key2, "worker-a", time.Minute)
	if err != nil {
		t.Fatalf("retry setup claim: %v", err)
	}
	if err := pg.MarkActionRetryable(ctx, e.ID, "flood_wait"); err != nil {
		t.Fatalf("mark retryable: %v", err)
	}
	e2, claimed4, err := pg.ClaimActionExecution(ctx, key2, "worker-b", time.Minute)
	if err != nil {
		t.Fatalf("re-claim after retryable: %v", err)
	}
	if !claimed4 || e2.AttemptCount != 2 {
		t.Fatalf("re-claim after retryable: got claimed=%v attempt=%d, want claimed=true attempt=2", claimed4, e2.AttemptCount)
	}
}
