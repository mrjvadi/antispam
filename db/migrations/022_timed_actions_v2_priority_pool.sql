-- ── Timed Actions v2, sub-step 2 (plan 018 §Phase C.2): priority + the
-- columns a bounded concurrent worker pool needs ─────────────────────────
-- Still Postgres-only — the Redis/Lua hot index is sub-step 3.

ALTER TABLE scheduled_tasks
    ADD COLUMN IF NOT EXISTS priority SMALLINT NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS dedup_key TEXT,
    ADD COLUMN IF NOT EXISTS lease_until TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS fencing_token BIGINT NOT NULL DEFAULT 0;

-- dedup_key is nullable and most tasks never set one (existing callers are
-- untouched this pass) — a plain UNIQUE constraint would only ever compare
-- non-null values anyway under Postgres' standard NULLs-are-distinct rule,
-- but a partial index says so explicitly and stays smaller.
CREATE UNIQUE INDEX IF NOT EXISTS idx_scheduled_tasks_dedup_key
    ON scheduled_tasks (dedup_key) WHERE dedup_key IS NOT NULL;

-- Replaces sub-step 1's (status, next_run_at) index — every query that used
-- it now also filters/orders by priority first (ORDER BY priority, run_at
-- per the plan), so the wider index covers it and the narrower one is dead
-- weight.
DROP INDEX IF EXISTS idx_scheduled_tasks_next_run_at;
CREATE INDEX IF NOT EXISTS idx_scheduled_tasks_priority_next_run_at
    ON scheduled_tasks (status, priority, next_run_at);
