-- ── Action execution lifecycle (plan 010 §9.1 / §0B) ─────────────────────────
-- PostgreSQL becomes the source of truth for a valuable action's workflow
-- state — a bare Redis SETNX claim (shared/redisstore.TryClaimActionIdempotency)
-- is not a completion marker on its own; this table is. Infrastructure only
-- this pass — no production call site is migrated to use it yet (see
-- shared/pgstore/actionexecutions.go's own doc comment).

CREATE TABLE IF NOT EXISTS action_executions (
    id                    BIGSERIAL PRIMARY KEY,
    idempotency_key       TEXT NOT NULL UNIQUE,
    status                TEXT NOT NULL DEFAULT 'pending', -- pending|executing|succeeded|retryable|permanent_failed|uncertain
    owner_instance        TEXT,
    lease_until           TIMESTAMPTZ,
    attempt_count         INT NOT NULL DEFAULT 0,
    selected_bot_id       BIGINT,
    telegram_result_class TEXT,
    last_error_class      TEXT,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at          TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_action_executions_status_lease ON action_executions (status, lease_until);
