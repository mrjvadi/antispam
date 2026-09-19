-- ── Federation public id (UX fix, direct user feedback) ─────────────────────
-- "شناسه از ۱ نباشه بیاد یه UUID ۱۰ کاراکتری" — the id shown to users by
-- /newfed and /fedinfo, and typed into /joinfed, must not be the bare
-- sequential federations.id (a user's very first federation confirmed as
-- "شناسه: [ 1 ]", which reads as a toy/incrementing counter, not a code
-- worth keeping private-ish or hard to guess).
--
-- federations.id stays exactly as-is — BIGSERIAL, still the one and only
-- primary key every foreign key (federation_groups, federation_admins,
-- federation_bans) references. This is purely an additive column: a
-- second, user-facing lookup key layered on top, resolved to the real
-- internal id at /joinfed time (shared/pgstore/federation.go's
-- GetFederationByPublicID) and never touching any FK relationship.
ALTER TABLE federations ADD COLUMN IF NOT EXISTS public_id TEXT;

-- Backfill: exactly one federation exists in production as of this
-- migration (id=1, name='سشیسشی') — a fixed, real value generated once
-- here rather than a second Go backfill step, since there is only the one
-- row and no concurrent writers to race. Every federation created after
-- this migration gets its public_id from CreateFederation's own
-- generate-and-retry loop instead (this UPDATE only ever fires for rows
-- that predate that code, which in production today means exactly id=1).
UPDATE federations SET public_id = 'fK7dQ9xR2m' WHERE public_id IS NULL;

ALTER TABLE federations ALTER COLUMN public_id SET NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_federations_public_id ON federations (public_id);
