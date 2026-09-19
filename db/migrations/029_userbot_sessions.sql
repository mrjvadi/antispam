-- ── Userbot pool session storage (Plan 090) ─────────────────────────────────
-- services/userbot-pool persists its MTProto session here instead of a
-- local file, so a redeploy/restart on a different host never loses the
-- session (a real user account's session cannot simply be "re-created" the
-- way a Bot API token can — losing it means a real re-login, phone/code/
-- 2FA and all). The session bytes are AES-256-GCM encrypted before they
-- ever reach this table (userbotpool's own dbsession.go) — this table
-- never holds plaintext key material, only ciphertext + the nonce needed
-- to decrypt it, matching this project's existing "never store a secret
-- unencrypted at rest" posture for anything more sensitive than a token.
--
-- slot (not user_id) is the primary key on purpose: a session doesn't
-- exist yet before first login, so there is no Telegram user ID to key on
-- until login already succeeded — slot is a stable operator-assigned
-- label (USERBOT_ACCOUNT_ID env var, "default" for Phase 0's single
-- account) chosen before any login happens. user_id is recorded once
-- known, purely for operational visibility (which real account is this).
CREATE TABLE IF NOT EXISTS userbot_sessions (
    slot           TEXT PRIMARY KEY,
    user_id        BIGINT,
    encrypted_data BYTEA NOT NULL,
    nonce          BYTEA NOT NULL,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
