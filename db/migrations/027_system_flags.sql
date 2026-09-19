-- ── Fleet-wide automation pause ─────────────────────────────────────────────
-- /globalpause (root-tier only, see cmdhandler/globaladmin.go) needs one
-- persistent, fleet-wide bit that every action-worker instance reads before
-- executing an AUTOMATED action (models.ActionRequest.RuleName != "") — a
-- human admin's own /ban or /warn must still work while automation is
-- paused, so this deliberately gates only the Rule Engine's output, never
-- the queue itself.
--
-- A generic key/value table rather than a single-purpose one-row table:
-- the next fleet-wide on/off knob (there will be one) reuses this instead
-- of its own migration.
CREATE TABLE IF NOT EXISTS system_flags (
    key        TEXT PRIMARY KEY,
    value      BOOLEAN NOT NULL DEFAULT false,
    updated_by BIGINT,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
