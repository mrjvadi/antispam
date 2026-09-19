-- ── Quarantine / Review Queue (phase 3K, prog.md §45) ───────────────────────
-- One row per medium-confidence Violation held for admin review instead of
-- an automatic action — see models.Violation.Confidence /
-- partitionByConfidence in message-analyzer. status transitions
-- pending -> approved|dismissed exactly once; resolved_at/resolved_by are
-- both set together at that point. status is also the future data source
-- Phase 4 (Moderation Intelligence Engine) needs for false positive/
-- negative tracking, per that phase's own description.
CREATE TABLE IF NOT EXISTS review_queue (
    id             BIGSERIAL PRIMARY KEY,
    group_id       BIGINT NOT NULL REFERENCES groups(id),
    user_id        BIGINT NOT NULL,
    message_id     BIGINT NOT NULL,
    violation_type TEXT NOT NULL,
    rule_name      TEXT,
    rule_version   TEXT,
    detail         TEXT,
    severity       INT NOT NULL,
    confidence     DOUBLE PRECISION,
    status         TEXT NOT NULL DEFAULT 'pending',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_at    TIMESTAMPTZ,
    resolved_by    BIGINT
);

CREATE INDEX IF NOT EXISTS idx_review_queue_group_status ON review_queue (group_id, status);
