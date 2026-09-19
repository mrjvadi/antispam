-- ── Moderation Intelligence Engine: learning-worker output ──────────────────
-- prog.md §32. The learning INPUT already exists and needs no new table:
-- audit_log is §32.1's "structured learning event", written on every
-- successful action, with rule_name distinguishing an automated decision
-- (rule_name set) from a human admin's own command (rule_name null).
-- review_queue.status supplies the approve/dismiss half. What was missing
-- is anywhere to put a CONCLUSION, and anything that periodically draws
-- one — this migration is the former, services/learning-worker the latter.
--
-- Nothing here is ever applied automatically. §32.5 is explicit ("One
-- admin action must not create a permanent rule") and lists the gates a
-- recommendation must pass: minimum sample size, confidence threshold,
-- time window, pattern deduplication, and admin approval. The first four
-- are enforced by the miner before a row is written; the fifth is why
-- these rows are proposals rendered in /panel, not settings changes.

-- learning_recommendations is the per-group conclusion table (§32.2:
-- "Learning must primarily be isolated per group. A phrase may be
-- acceptable in a crypto group and advertising in a university group.").
CREATE TABLE IF NOT EXISTS learning_recommendations (
    id          BIGSERIAL PRIMARY KEY,
    group_id    BIGINT NOT NULL,
    -- rule_false_positive | coverage_gap | ad_domain
    kind        TEXT NOT NULL,
    -- What the recommendation is about: a rule name, a domain, or "" for
    -- a whole-group observation. Together with kind+group_id this is the
    -- deduplication key §32.5 requires — a re-run updates the existing
    -- row's evidence instead of stacking a duplicate proposal.
    subject     TEXT NOT NULL DEFAULT '',
    -- Supporting counts, kept so /panel can show admins the actual
    -- evidence ("46 of 49") rather than a bare verdict.
    sample_size INT NOT NULL DEFAULT 0,
    hits        INT NOT NULL DEFAULT 0,
    confidence  DOUBLE PRECISION NOT NULL DEFAULT 0,
    detail      TEXT NOT NULL DEFAULT '',
    -- pending | applied | dismissed. An admin's dismissal is durable:
    -- the miner refreshes evidence on a dismissed row but never flips it
    -- back to pending, so a rejected proposal stays rejected.
    status      TEXT NOT NULL DEFAULT 'pending',
    window_days INT NOT NULL DEFAULT 14,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_by BIGINT,
    UNIQUE (group_id, kind, subject)
);

CREATE INDEX IF NOT EXISTS idx_learning_rec_group
    ON learning_recommendations (group_id, status, confidence DESC);

-- global_patterns is §32.8's Global Pattern Library. That section is
-- emphatic about its limits: "Share anonymized patterns only. Do not
-- share raw messages by default. Must be: Opt-in, Privacy-aware." So the
-- only thing that ever crosses a group boundary here is a bare domain
-- string plus counts — never a message, a user id, or a group id. The
-- contributing groups are counted, not listed.
CREATE TABLE IF NOT EXISTS global_patterns (
    -- ad_domain is the only kind for now; the column exists so a future
    -- pattern type doesn't need a schema change.
    kind        TEXT NOT NULL,
    pattern     TEXT NOT NULL,
    group_count INT NOT NULL DEFAULT 0,
    hit_count   INT NOT NULL DEFAULT 0,
    first_seen  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, pattern)
);

CREATE INDEX IF NOT EXISTS idx_global_patterns_rank
    ON global_patterns (kind, group_count DESC, hit_count DESC);
