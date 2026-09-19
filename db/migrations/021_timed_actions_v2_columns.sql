-- ── Timed Actions v2, sub-step 1 (plan 018 §Phase C.1): additive columns +
-- backoff + DLQ ──────────────────────────────────────────────────────────
-- Low-risk, no Redis — per the plan's own internal ordering, the hot
-- Redis/Lua index and priority/concurrent-pool execution are separate,
-- later sub-steps. This sub-step alone fixes a real bug: MarkTaskFailed
-- previously reverted a failed task straight back to 'pending' with no
-- backoff at all, so it retried every single 5-second poll tick, 5 times,
-- then went 'failed' and was never looked at again — no DLQ, no metric,
-- no alert. A critical task (e.g. an unban) could die silently.

ALTER TABLE scheduled_tasks
    ADD COLUMN IF NOT EXISTS next_run_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS last_error TEXT;

-- Widen the status enum to add 'dlq' — a genuinely terminal state distinct
-- from 'failed' (which no code path ever queries again today), so a
-- future admin tool can list/requeue DLQ'd tasks specifically.
ALTER TABLE scheduled_tasks DROP CONSTRAINT IF EXISTS scheduled_tasks_status_check;
ALTER TABLE scheduled_tasks ADD CONSTRAINT scheduled_tasks_status_check
    CHECK (status IN ('pending', 'processing', 'done', 'failed', 'dlq'));

-- ClaimDueTasks now filters on COALESCE(next_run_at, run_at) — this index
-- keeps that claim query sargable for both fresh tasks (next_run_at NULL,
-- falls back to run_at) and backoff-delayed retries.
CREATE INDEX IF NOT EXISTS idx_scheduled_tasks_next_run_at ON scheduled_tasks (status, next_run_at);
