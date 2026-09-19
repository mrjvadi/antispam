-- ── Message lifecycle: durable receipt + cleanup schema (plan 015 §7, Phase D) ──
-- A durable record of every bot-authored message action-worker's send path
-- successfully produced a TelegramMessageRef for (plan 015 §8, plans
-- 061/062), plus the scheduled deletion job derived from its resolved
-- MessageLifetimePolicy (plans 057/058). Infrastructure only this pass —
-- no production call site (action-worker's execute()/finish()) is migrated
-- to write these yet; §7.2's own "چرا scheduled_tasks.payload کافی نیست"
-- rationale (batching, deadline, cancellation, status, bot/chat grouping,
-- observability that a generic JSONB task can't give cheaply) is why this
-- gets its own table pair instead of reusing shared/scheduler.
--
-- Deviates from §7's own UUID PRIMARY KEY suggestion: every other table in
-- this schema (review_queue, action_executions, rule_repository, ...) uses
-- BIGSERIAL — followed that established project-wide convention instead,
-- rather than introducing the only UUID-keyed table in the schema.
-- action_id similarly uses TEXT, matching action_executions.idempotency_key's
-- exact type (both are ActionRequest's idempotencyKeyFor(req) string, not a
-- literal UUID column type).

CREATE TABLE IF NOT EXISTS telegram_message_receipts (
    id             BIGSERIAL PRIMARY KEY,
    action_id      TEXT NOT NULL UNIQUE,
    chat_id        BIGINT NOT NULL,
    message_id     BIGINT NOT NULL,
    sender_bot_id  BIGINT NOT NULL,
    surface        TEXT NOT NULL,
    sent_at        TIMESTAMPTZ NOT NULL,
    lifetime_mode  TEXT NOT NULL,
    delete_due_at  TIMESTAMPTZ,
    thread_id      BIGINT,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (chat_id, message_id)
);

CREATE TABLE IF NOT EXISTS message_cleanup_jobs (
    id               BIGSERIAL PRIMARY KEY,
    receipt_id       BIGINT NOT NULL UNIQUE REFERENCES telegram_message_receipts(id),
    chat_id          BIGINT NOT NULL,
    message_id       BIGINT NOT NULL,
    sender_bot_id    BIGINT NOT NULL,
    due_at           TIMESTAMPTZ NOT NULL,
    deadline_at      TIMESTAMPTZ NOT NULL,
    next_attempt_at  TIMESTAMPTZ NOT NULL,
    status           TEXT NOT NULL DEFAULT 'pending', -- pending|leased|succeeded|already_gone|retryable|failed|expired|cancelled
    lease_owner      TEXT,
    lease_until      TIMESTAMPTZ,
    attempt_count    INT NOT NULL DEFAULT 0,
    last_error_class TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at     TIMESTAMPTZ,
    UNIQUE (chat_id, message_id)
);

-- §7.2's own three named indexes:
-- 1. batch/claim scan, restricted to the two states a claimer ever picks up.
CREATE INDEX IF NOT EXISTS idx_message_cleanup_jobs_claim
    ON message_cleanup_jobs (next_attempt_at, due_at)
    WHERE status IN ('pending', 'retryable');
-- 2. per-bot-per-chat batching (Telegram's own deleteMessages batches by chat).
CREATE INDEX IF NOT EXISTS idx_message_cleanup_jobs_batching
    ON message_cleanup_jobs (sender_bot_id, chat_id, due_at);
-- 3. lease recovery — an expired lease on a still-'leased' row means its
--    owner crashed/died; this index makes finding those rows cheap.
CREATE INDEX IF NOT EXISTS idx_message_cleanup_jobs_lease_recovery
    ON message_cleanup_jobs (lease_until)
    WHERE status = 'leased';
