-- ── Behavior Intelligence (plan 008 §7) ─────────────────────────────────────
-- Aggregates only — no raw message text is ever stored here (plan 008 §7.1's
-- privacy principle). behavior_incidents.evidence_ref points at the existing
-- violation_evidence/review_queue rows (Mongo/Postgres) when one exists; it
-- never duplicates their content.

CREATE TABLE IF NOT EXISTS user_behavior_profiles (
    user_id           BIGINT PRIMARY KEY REFERENCES users(id),
    global_risk_score DOUBLE PRECISION NOT NULL DEFAULT 0,
    trust_score       DOUBLE PRECISION NOT NULL DEFAULT 0,
    total_messages    BIGINT NOT NULL DEFAULT 0,
    total_violations  BIGINT NOT NULL DEFAULT 0,
    total_groups_seen BIGINT NOT NULL DEFAULT 0,
    first_seen_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    model_version     TEXT NOT NULL DEFAULT 'v1',
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS user_group_behavior (
    user_id          BIGINT NOT NULL REFERENCES users(id),
    group_id         BIGINT NOT NULL REFERENCES groups(id),
    message_count    BIGINT NOT NULL DEFAULT 0,
    violation_count  BIGINT NOT NULL DEFAULT 0,
    warn_count       BIGINT NOT NULL DEFAULT 0,
    ban_count        BIGINT NOT NULL DEFAULT 0,
    captcha_failures BIGINT NOT NULL DEFAULT 0,
    risk_score       DOUBLE PRECISION NOT NULL DEFAULT 0,
    first_seen_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, group_id)
);

CREATE TABLE IF NOT EXISTS behavior_daily (
    day           DATE NOT NULL,
    user_id       BIGINT NOT NULL REFERENCES users(id),
    group_id      BIGINT REFERENCES groups(id), -- NULL = global aggregate row
    message_count BIGINT NOT NULL DEFAULT 0,
    flood_hits    BIGINT NOT NULL DEFAULT 0,
    spam_hits     BIGINT NOT NULL DEFAULT 0,
    nsfw_hits     BIGINT NOT NULL DEFAULT 0,
    joins         BIGINT NOT NULL DEFAULT 0,
    invites       BIGINT NOT NULL DEFAULT 0
);

-- PRIMARY KEY can't reference an expression like COALESCE(group_id, 0)
-- directly, so the (day, user_id, group_id) uniqueness — with NULL
-- group_id meaning the one global aggregate row per (day, user_id) — is a
-- unique index instead of a table constraint.
CREATE UNIQUE INDEX IF NOT EXISTS idx_behavior_daily_unique
    ON behavior_daily (day, user_id, COALESCE(group_id, 0));

CREATE TABLE IF NOT EXISTS behavior_incidents (
    id           BIGSERIAL PRIMARY KEY,
    user_id      BIGINT NOT NULL REFERENCES users(id),
    group_id     BIGINT REFERENCES groups(id),
    signal_type  TEXT NOT NULL,
    severity     INT NOT NULL DEFAULT 1,
    confidence   DOUBLE PRECISION,
    rule_name    TEXT,
    evidence_ref TEXT,
    metadata     JSONB,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_behavior_incidents_user ON behavior_incidents (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_behavior_daily_user ON behavior_daily (user_id, day DESC);
CREATE INDEX IF NOT EXISTS idx_user_group_behavior_group ON user_group_behavior (group_id);
