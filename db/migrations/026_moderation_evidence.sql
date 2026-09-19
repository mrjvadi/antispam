-- ── What an admin's manual decision was actually about ──────────────────────
-- prog.md §32.4: "A false negative occurs when: Bot does nothing, Admin
-- manually moderates. Use this to: Detect missing Rule, Learn advertisement
-- pattern, Suggest blacklist, Recommend sensitivity adjustment."
--
-- None of that was possible before this table (added 2026-08-18). audit_log
-- records that an admin banned someone — target, action, command, duration —
-- but nothing about the content they were reacting to. violation_evidence
-- only ever has rows for violations the BOT detected, which is exactly when
-- a false negative is NOT happening. So the learning loop was circular: it
-- could re-confirm domains the link lock already blocked, and could never
-- discover a new advertising pattern from an admin cleaning one up by hand.
--
-- One row is written at the moment an admin manually moderates, capturing
-- the derived features of that user's recent messages in that group (from
-- the short Redis ring buffer — see shared/redisstore/recentfeatures.go).
-- This is the "last ~10 messages" lookback: a ban is a judgement about a
-- user's recent conduct, not only about the single replied-to message.
--
-- Derived features only, never raw message text — §15.2 ("Do not keep raw
-- content forever") and §32.8 ("Do not share raw messages by default").
CREATE TABLE IF NOT EXISTS moderation_evidence (
    id         BIGSERIAL PRIMARY KEY,
    group_id   BIGINT NOT NULL,
    user_id    BIGINT NOT NULL,
    admin_id   BIGINT NOT NULL,
    -- ban | mute | kick | warn — actions that express a judgement about a
    -- specific PERSON. purge is deliberately excluded (see
    -- cmdhandler.manualModerationActions): it deletes a RANGE of messages
    -- and sweeps up whatever else happened to be in that range, so its
    -- contents are not evidence about anyone.
    action     TEXT NOT NULL,
    -- true when the bot had taken no automated action against this user in
    -- this group recently: the strict §32.4 false-negative case, as opposed
    -- to an admin escalating something the bot already flagged.
    bot_missed BOOLEAN NOT NULL DEFAULT true,
    -- Derived features of the user's recent messages, newest first.
    features   JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_moderation_evidence_group
    ON moderation_evidence (group_id, created_at DESC);

-- GIN index on the features payload so the domain miner can filter on
-- containment rather than scanning every row in the window.
CREATE INDEX IF NOT EXISTS idx_moderation_evidence_features
    ON moderation_evidence USING GIN (features);
