-- ── Scheduled Posts (plan 008 §11.1) ─────────────────────────────────────────
-- Job definition lives in PostgreSQL (per plan's own instruction); actual
-- firing reuses shared/scheduler.Store (already lease-based/crash-safe) —
-- no new scheduling mechanism, just a new task type handled by action-worker.

CREATE TABLE IF NOT EXISTS scheduled_posts (
    id               BIGSERIAL PRIMARY KEY,
    group_id         BIGINT NOT NULL REFERENCES groups(id),
    created_by       BIGINT REFERENCES users(id),
    text             TEXT,
    photo_file_id    TEXT,
    buttons          JSONB,
    -- NULL = one-time; > 0 = repeat every N seconds after each successful send.
    recurrence_secs  INT,
    timezone         TEXT NOT NULL DEFAULT 'UTC',
    next_run_at      TIMESTAMPTZ NOT NULL,
    status           TEXT NOT NULL DEFAULT 'active', -- active | paused | cancelled | completed | failed
    auto_delete_secs INT,
    max_attempts     INT NOT NULL DEFAULT 3,
    attempt_count    INT NOT NULL DEFAULT 0,
    last_run_at      TIMESTAMPTZ,
    last_result      TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS scheduled_post_runs (
    id         BIGSERIAL PRIMARY KEY,
    post_id    BIGINT NOT NULL REFERENCES scheduled_posts(id),
    run_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    status     TEXT NOT NULL, -- success | failed
    error      TEXT,
    message_id BIGINT
);

CREATE INDEX IF NOT EXISTS idx_scheduled_posts_group ON scheduled_posts (group_id);
CREATE INDEX IF NOT EXISTS idx_scheduled_post_runs_post ON scheduled_post_runs (post_id, run_at DESC);
