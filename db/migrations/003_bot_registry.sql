-- ── Multi-bot registry (V2) ───────────────────────────────────────────────────
-- Extends the existing `bots` table with the fields gateway needs to manage
-- bot1..bot10 as independent, individually-configured connections.
ALTER TABLE bots
    ADD COLUMN IF NOT EXISTS label        TEXT UNIQUE,        -- 'bot1'..'bot10'
    ADD COLUMN IF NOT EXISTS mode         TEXT NOT NULL DEFAULT 'polling' CHECK (mode IN ('polling', 'webhook')),
    ADD COLUMN IF NOT EXISTS webhook_path TEXT,                -- '/webhook/<label>' when mode = 'webhook'
    ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW();

CREATE TRIGGER bots_updated_at BEFORE UPDATE ON bots FOR EACH ROW EXECUTE FUNCTION set_updated_at();
