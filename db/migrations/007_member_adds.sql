-- ── Member adds (for /info's "تعداد اد" — how many members a user has
-- added/invited to a group) ───────────────────────────────────────────────
-- One row per member added by another member (self-joins via invite link
-- are never recorded — adder_id == added_user_id in that case, and that
-- distinction is enforced by the caller, not this schema). Both "today"
-- and "all-time" counts are derived from this table by filtering added_at.
CREATE TABLE IF NOT EXISTS member_adds (
    id             BIGSERIAL PRIMARY KEY,
    group_id       BIGINT NOT NULL REFERENCES groups(id),
    adder_id       BIGINT NOT NULL,
    added_user_id  BIGINT NOT NULL,
    added_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_member_adds_group_adder ON member_adds (group_id, adder_id);
