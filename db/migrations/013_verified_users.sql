-- ── Global verified users (plan 008 §9.2) ───────────────────────────────────
-- One row per user who has ever passed a captcha with global verification
-- recorded — durable in PostgreSQL, never Redis (plan 008 §6.3: Redis is
-- cache/state, not source of truth). A group only *trusts* this record when
-- its own Settings.SkipVerifiedUsers is on; the row itself is global and not
-- scoped to the group that first verified the user.
CREATE TABLE IF NOT EXISTS verified_users (
    user_id     BIGINT PRIMARY KEY REFERENCES users(id),
    method      TEXT NOT NULL,
    source_group_id BIGINT,
    verified_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at  TIMESTAMPTZ,
    revoked_at  TIMESTAMPTZ,
    revoked_by  BIGINT
);

CREATE INDEX IF NOT EXISTS idx_verified_users_active
    ON verified_users (user_id) WHERE revoked_at IS NULL;
