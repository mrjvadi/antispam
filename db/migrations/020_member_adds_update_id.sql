-- ── member_adds retry-safety (plan 001) ──────────────────────────────────────
-- events-manager Naks a chat-action event when a publish fails, so handleJoin
-- can legitimately re-run. RecordMemberAdd was a plain INSERT, so a retry
-- double-counted the adder's "تعداد اد" stat and could falsely satisfy
-- forced-add's threshold.
--
-- update_id makes the row idempotent per source event while still allowing a
-- genuine re-add (user leaves, same person re-adds them) to count again,
-- because that arrives as a different Telegram update. Existing rows predate
-- this and get NULL, which the partial unique index deliberately ignores.
ALTER TABLE member_adds
    ADD COLUMN IF NOT EXISTS update_id BIGINT;

CREATE UNIQUE INDEX IF NOT EXISTS idx_member_adds_update
    ON member_adds (group_id, update_id)
    WHERE update_id IS NOT NULL;
