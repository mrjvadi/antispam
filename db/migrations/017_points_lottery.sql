-- ── Points/Levels + Lottery (plan 008 §14.1/§14.2) ──────────────────────────
-- Explicitly optional/P3 community features — never part of core moderation,
-- plugin-like and disable-able per the plan's own instruction.

CREATE TABLE IF NOT EXISTS points_ledger (
    id         BIGSERIAL PRIMARY KEY,
    group_id   BIGINT NOT NULL REFERENCES groups(id),
    user_id    BIGINT NOT NULL REFERENCES users(id),
    points     INT NOT NULL,
    reason     TEXT,
    source     TEXT NOT NULL, -- message | checkin | manual
    actor_id   BIGINT REFERENCES users(id), -- set only for manual adjustments
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_points_ledger_group_user_time ON points_ledger (group_id, user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_points_ledger_group_time ON points_ledger (group_id, created_at DESC);

-- Materialized balance kept in sync with points_ledger inside the same
-- transaction on every write (plan 008 §14.1: "balance/materialized
-- aggregate جدا" from the append-only ledger).
CREATE TABLE IF NOT EXISTS points_balance (
    group_id   BIGINT NOT NULL REFERENCES groups(id),
    user_id    BIGINT NOT NULL REFERENCES users(id),
    balance    BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, user_id)
);

-- Idempotent daily sign-in — the (group_id, user_id, day) primary key
-- itself is the idempotency guard, no separate check-then-write race.
CREATE TABLE IF NOT EXISTS points_checkins (
    group_id   BIGINT NOT NULL REFERENCES groups(id),
    user_id    BIGINT NOT NULL REFERENCES users(id),
    day        DATE NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, user_id, day)
);

CREATE TABLE IF NOT EXISTS lotteries (
    id           BIGSERIAL PRIMARY KEY,
    group_id     BIGINT NOT NULL REFERENCES groups(id),
    created_by   BIGINT REFERENCES users(id),
    prize_text   TEXT NOT NULL,
    winner_count INT NOT NULL DEFAULT 1,
    status       TEXT NOT NULL DEFAULT 'open', -- open | drawn | cancelled
    seed         BIGINT,
    message_id   BIGINT,
    ends_at      TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    drawn_at     TIMESTAMPTZ
);

-- The primary key is the duplicate-join guard (plan 008 §14.2: "جلوگیری
-- از duplicate join").
CREATE TABLE IF NOT EXISTS lottery_entries (
    lottery_id BIGINT NOT NULL REFERENCES lotteries(id),
    user_id    BIGINT NOT NULL REFERENCES users(id),
    joined_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (lottery_id, user_id)
);

CREATE TABLE IF NOT EXISTS lottery_winners (
    lottery_id BIGINT NOT NULL REFERENCES lotteries(id),
    user_id    BIGINT NOT NULL REFERENCES users(id),
    PRIMARY KEY (lottery_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_lotteries_group_status ON lotteries (group_id, status);
