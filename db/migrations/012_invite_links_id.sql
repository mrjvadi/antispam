-- ── Invite link short id ────────────────────────────────────────────────────
-- invite_links.link (the real Telegram URL) stays the primary key —
-- RecordInviteJoin/GetInviteJoinCount/FlagInviteLink already key on it and
-- nothing here changes that. This just adds a short numeric handle so
-- /revokelink and /linkstats (plan 008 §8.8) don't require an admin to
-- copy-paste a full invite URL into a Telegram command.
ALTER TABLE invite_links ADD COLUMN IF NOT EXISTS id BIGSERIAL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_invite_links_id ON invite_links (id);

-- name/expires_at/member_limit/revoked are only known for links this bot
-- itself created via /newlink — a link this system only ever observed a
-- join through (never created) has these all NULL/false, which is exactly
-- correct (unknown, not a real default).
ALTER TABLE invite_links ADD COLUMN IF NOT EXISTS name TEXT;
ALTER TABLE invite_links ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;
ALTER TABLE invite_links ADD COLUMN IF NOT EXISTS member_limit INT;
ALTER TABLE invite_links ADD COLUMN IF NOT EXISTS creates_join_request BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE invite_links ADD COLUMN IF NOT EXISTS revoked BOOLEAN NOT NULL DEFAULT FALSE;
