-- ── Audit explainability (prog.md §23) ───────────────────────────────────────
-- Extends the append-only audit_log with the fields prog.md §23 requires
-- beyond "who/what/why": which Rule produced an automated decision and its
-- version, a confidence score when the source was a probabilistic model
-- (NSFW/scam classifiers), the Action Bot actually selected to execute it,
-- the raw Telegram API outcome classification, and the trace ID so an
-- audit row can be correlated back to a full request trace. All columns
-- are nullable — a direct admin command (e.g. /ban) has no Rule/confidence,
-- and rows written before this migration simply have them unset.
ALTER TABLE audit_log
    ADD COLUMN IF NOT EXISTS rule_name            TEXT,
    ADD COLUMN IF NOT EXISTS rule_version          TEXT,
    ADD COLUMN IF NOT EXISTS confidence            DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS selected_action_bot   BIGINT,
    ADD COLUMN IF NOT EXISTS telegram_api_result   TEXT,
    ADD COLUMN IF NOT EXISTS trace_id              TEXT;

CREATE INDEX IF NOT EXISTS idx_audit_log_trace ON audit_log (trace_id) WHERE trace_id IS NOT NULL;
