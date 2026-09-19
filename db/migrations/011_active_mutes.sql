-- ── Active mutes ────────────────────────────────────────────────────────────
-- Telegram's Bot API has no "list restricted members" call — the only way
-- to answer "/mutelist" (plan 008 §8.3) is to track our own mutes/unmutes
-- as action-worker actually executes them. One row per currently-muted
-- (group, user); cleared on unmute, ban, or kick (removal from the group
-- makes "muted" moot). This is deliberately narrower than a general
-- group_sanctions table (plan 008 §6.2's suggested full ban/mute/warn/kick
-- history model) — that is a bigger, separate data-model decision; this
-- table only answers "who is muted right now," nothing historical.
CREATE TABLE IF NOT EXISTS active_mutes (
    group_id    BIGINT NOT NULL REFERENCES groups(id),
    user_id     BIGINT NOT NULL REFERENCES users(id),
    muted_by    BIGINT REFERENCES users(id),
    reason      TEXT,
    expires_at  TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_active_mutes_group ON active_mutes (group_id);
