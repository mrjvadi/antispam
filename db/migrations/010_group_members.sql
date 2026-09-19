-- ── Group membership registry ───────────────────────────────────────────────
-- Telegram never pushes a full member list, so this is built up
-- opportunistically: dispatcher upserts a row every time it sees a message
-- or join event from a user in a group (throttled — see
-- shared/redisstore's TryClaimGroupMemberSeen). Backs /finduser's "which
-- groups is this user in" lookup and any future per-group "who do we know
-- about" feature (tagging/mentioning every known member).
CREATE TABLE IF NOT EXISTS group_members (
    group_id    BIGINT NOT NULL REFERENCES groups(id),
    user_id     BIGINT NOT NULL REFERENCES users(id),
    first_seen  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_group_members_user ON group_members (user_id);
