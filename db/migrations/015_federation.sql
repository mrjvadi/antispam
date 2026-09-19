-- ── Federation (plan 008 §10) ────────────────────────────────────────────────
-- Distinct from the existing bot-owner-level global ban: a federation is an
-- opt-in network of groups with its own owner/admins/ban list, independent
-- of who owns this bot deployment.

CREATE TABLE IF NOT EXISTS federations (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT NOT NULL,
    owner_id   BIGINT NOT NULL REFERENCES users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS federation_groups (
    federation_id BIGINT NOT NULL REFERENCES federations(id),
    group_id      BIGINT NOT NULL REFERENCES groups(id),
    joined_by     BIGINT REFERENCES users(id),
    joined_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Enforcement pause (plan 008 §10: "گروه بتواند enforcement federation
    -- را pause کند بدون ازبین‌بردن membership") — fban fan-out skips a
    -- paused group without removing its federation_groups row.
    paused        BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (federation_id, group_id)
);

CREATE TABLE IF NOT EXISTS federation_admins (
    federation_id BIGINT NOT NULL REFERENCES federations(id),
    user_id       BIGINT NOT NULL REFERENCES users(id),
    permissions   INT NOT NULL DEFAULT 0,
    added_by      BIGINT REFERENCES users(id),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (federation_id, user_id)
);

CREATE TABLE IF NOT EXISTS federation_bans (
    id            BIGSERIAL PRIMARY KEY,
    federation_id BIGINT NOT NULL REFERENCES federations(id),
    user_id       BIGINT NOT NULL REFERENCES users(id),
    reason        TEXT,
    actor_id      BIGINT REFERENCES users(id),
    status        TEXT NOT NULL DEFAULT 'active', -- active | revoked
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at    TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_federation_bans_active
    ON federation_bans (federation_id, user_id) WHERE status = 'active';
CREATE INDEX IF NOT EXISTS idx_federation_groups_group ON federation_groups (group_id);
