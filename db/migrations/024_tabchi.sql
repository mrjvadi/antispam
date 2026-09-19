-- ── Tabchi (تبچی) detection registry ────────────────────────────────────────
-- A "تبچی" is Telegram's own well-known term for an automated advertising
-- account: it auto-joins many groups from links it harvests, then blasts the
-- same promotional message across all of them. Detecting one is NOT the same
-- as detecting "the same text in several groups" — a real person announcing
-- something useful across the groups they belong to looks identical to a
-- naive cross-group counter, which is exactly why CrossGroupRule's old
-- always-on global ban produced false positives.
--
-- The distinguishing signal is a RATIO, not a count: a Tabchi's messages are
-- (almost) exclusively ads, while a real user posting the occasional
-- announcement has a large body of ordinary conversation around it. That
-- ratio is computed from ad_messages here against user_behavior_profiles
-- .total_messages (already maintained by behavior-analyzer), gated on a
-- minimum sample size so a brand-new account's single ad can't read as 100%.
--
-- Two further gates live in the producer (message-analyzer), not here:
--   1. evidence is only ever recorded from a group/topic that actually
--      FORBIDS advertising (link lock or forward lock on). An ad posted in a
--      group whose whole purpose is advertising is normal behavior there and
--      must never count against the sender.
--   2. enforcement is per-group and opt-in (Settings.BlockTabchi) — this
--      table is a shared observation, never an automatic global punishment.
CREATE TABLE IF NOT EXISTS tabchi_suspects (
    user_id       BIGINT PRIMARY KEY REFERENCES users(id),
    -- watching  = enough evidence to track, not enough to act on
    -- confirmed = acted on wherever a group opted in via BlockTabchi
    -- cleared   = manually exonerated; never re-scored automatically
    status        TEXT NOT NULL DEFAULT 'watching',
    score         DOUBLE PRECISION NOT NULL DEFAULT 0,
    ad_messages   BIGINT NOT NULL DEFAULT 0,
    groups_hit    BIGINT NOT NULL DEFAULT 0,
    bio_link      BOOLEAN NOT NULL DEFAULT false,
    honeypot_hit  BOOLEAN NOT NULL DEFAULT false,
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    confirmed_at  TIMESTAMPTZ,
    resolved_by   BIGINT,
    reason        TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_tabchi_status ON tabchi_suspects (status);

-- tabchi_evidence is the explainability half (prog.md §23's "explainable,
-- not a black box"): every score change traces back to concrete rows an
-- admin can read before confirming or clearing a suspect. Deliberately
-- append-only — a cleared suspect keeps their history.
CREATE TABLE IF NOT EXISTS tabchi_evidence (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT NOT NULL REFERENCES users(id),
    -- cross_group | link_spam | forwarded | bio_link | honeypot_join
    kind       TEXT NOT NULL,
    group_id   BIGINT,
    detail     TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_tabchi_evidence_user ON tabchi_evidence (user_id, created_at DESC);
