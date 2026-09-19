-- ── Rule Repository v1: workflow/history (plan 009 §15.2) ────────────────────
-- Rule *configuration* lives in MongoDB (shared/mongostore's rule_definitions
-- collection, flexible/document-shaped); these tables hold the
-- PostgreSQL-appropriate structured workflow data plan 009 §15.2 assigns to
-- Postgres instead. Linked to Mongo's rule_id/version by plain reference
-- (rule_id TEXT), not a distributed transaction — plan 009's own explicit
-- instruction. Scoped to v1's two tables (rule_feedback,
-- rule_activation_history); rule_recommendations, rule_evaluation_stats,
-- ai_classification_audit, and the review-queue/canary extensions §15.2 also
-- names are not built this pass — they depend on the learning-worker and
-- ai-classifier service, neither of which exist yet.
--
-- Infrastructure only — no production call site writes to these yet; the
-- Dynamic Rule DSL/compiler and any live Rule Engine consumer of
-- rule_definitions are separate, larger, not-yet-built follow-ups.

CREATE TABLE IF NOT EXISTS rule_feedback (
    id           BIGSERIAL PRIMARY KEY,
    rule_id      TEXT NOT NULL,
    rule_version INT NOT NULL,
    group_id     BIGINT,
    source       TEXT NOT NULL, -- review_approve|review_dismiss|admin_manual|reversal|explicit_exception|explicit_create|report_outcome
    outcome      TEXT NOT NULL, -- positive|negative
    message_id   BIGINT,
    user_id      BIGINT,
    detail       TEXT,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_rule_feedback_rule ON rule_feedback (rule_id, rule_version);
CREATE INDEX IF NOT EXISTS idx_rule_feedback_group ON rule_feedback (group_id);

CREATE TABLE IF NOT EXISTS rule_activation_history (
    id           BIGSERIAL PRIMARY KEY,
    rule_id      TEXT NOT NULL,
    rule_version INT NOT NULL,
    group_id     BIGINT, -- NULL for global/federation-scoped rules
    from_status  TEXT,
    to_status    TEXT NOT NULL,
    actor        TEXT NOT NULL, -- 'system' or an admin user_id as text
    reason       TEXT,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_rule_activation_history_rule ON rule_activation_history (rule_id, rule_version);
