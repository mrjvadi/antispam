-- ── Invite tracking (prog.md §34) ─────────────────────────────────────────
-- One row per invite link this system has ever seen a join through
-- (Telegram's chat_member update carries invite_link only when it knows
-- which link was used — not every join is attributable). join_count lets
-- a link producing disproportionate spam be flagged for review/disabling.
CREATE TABLE IF NOT EXISTS invite_links (
    link         TEXT PRIMARY KEY,
    group_id     BIGINT NOT NULL REFERENCES groups(id),
    creator_id   BIGINT NOT NULL,
    join_count   BIGINT NOT NULL DEFAULT 0,
    flagged      BOOLEAN NOT NULL DEFAULT FALSE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_invite_links_group ON invite_links (group_id);
