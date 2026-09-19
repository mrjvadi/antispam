-- ── Bot Registry: per-group bot membership + Telegram capability tracking ────
-- Replaces the dead `bot_group_assignments` (defined in 001, never referenced
-- by any Go code) with a stable historical record of which bot is in which
-- group and what Telegram admin rights it holds there. This is the durable
-- source of truth behind shared/botregistry's Redis-cached candidate list —
-- runtime health/leases live in Redis only, per prog.md §7/§8.
DROP TABLE IF EXISTS bot_group_assignments;

CREATE TABLE IF NOT EXISTS bot_group_permissions (
    bot_id       BIGINT      NOT NULL REFERENCES bots(id),
    group_id     BIGINT      NOT NULL REFERENCES groups(id),
    can_ban      BOOLEAN     NOT NULL DEFAULT false,
    can_mute     BOOLEAN     NOT NULL DEFAULT false,
    can_delete   BOOLEAN     NOT NULL DEFAULT false,
    can_restrict BOOLEAN     NOT NULL DEFAULT false,
    joined_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (bot_id, group_id)
);

CREATE INDEX idx_bot_group_permissions_group ON bot_group_permissions (group_id);

CREATE TRIGGER bot_group_permissions_updated_at BEFORE UPDATE ON bot_group_permissions
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ── Dead-letter store (Phase B, reliable NATS processing) ────────────────────
-- Populated once a consumer exhausts MaxDeliver on a message instead of
-- letting JetStream silently drop it — queryable for investigation/replay.
CREATE TABLE IF NOT EXISTS dead_letters (
    id          BIGSERIAL   PRIMARY KEY,
    subject     TEXT        NOT NULL,
    payload     BYTEA       NOT NULL,
    last_error  TEXT,
    attempts    INT         NOT NULL DEFAULT 1,
    first_seen  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_dead_letters_subject ON dead_letters (subject, last_seen DESC);

-- ── Durable scheduler (Phase B) ───────────────────────────────────────────────
-- Replaces in-process `go func(){ time.Sleep(...) }()` timers (action-worker's
-- warn-message auto-delete, sybil-detection's raid auto-reopen) so a delayed
-- operation survives a process crash/restart.
CREATE TABLE IF NOT EXISTS scheduled_tasks (
    id          BIGSERIAL   PRIMARY KEY,
    task_type   TEXT        NOT NULL,   -- 'delete_message', 'reopen_group', ...
    payload     JSONB       NOT NULL,
    run_at      TIMESTAMPTZ NOT NULL,
    status      TEXT        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'processing', 'done', 'failed')),
    attempts    INT         NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_scheduled_tasks_due ON scheduled_tasks (run_at) WHERE status = 'pending';

CREATE TRIGGER scheduled_tasks_updated_at BEFORE UPDATE ON scheduled_tasks
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
