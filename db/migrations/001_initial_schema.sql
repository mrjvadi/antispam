-- ── Users ────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS users (
    id            BIGINT PRIMARY KEY,           -- Telegram user_id
    username      TEXT,
    first_name    TEXT,
    last_name     TEXT,
    is_bot        BOOLEAN     NOT NULL DEFAULT false,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_users_username ON users (username) WHERE username IS NOT NULL;

-- ── Groups ───────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS groups (
    id                  BIGINT PRIMARY KEY,      -- Telegram chat_id (negative)
    title               TEXT,
    username            TEXT,
    -- Feature flags per group
    anti_spam_enabled   BOOLEAN NOT NULL DEFAULT true,
    nsfw_scan_enabled   BOOLEAN NOT NULL DEFAULT true,
    cross_group_enabled BOOLEAN NOT NULL DEFAULT true,
    -- Tunable thresholds (NULL = use global default)
    flood_max_msgs      INT,
    flood_window_secs   INT,
    max_links_allowed   INT,
    warn_limit          INT     NOT NULL DEFAULT 3,  -- warns before auto-ban
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ── Admin permissions ─────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS admin_permissions (
    id         BIGSERIAL   PRIMARY KEY,
    group_id   BIGINT      NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    user_id    BIGINT      NOT NULL REFERENCES users(id)  ON DELETE CASCADE,
    -- Permission bitmask: 1=ban 2=mute 4=delete 8=warn 16=config
    permissions INT        NOT NULL DEFAULT 7, -- ban+mute+delete by default
    added_by   BIGINT      REFERENCES users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (group_id, user_id)
);

CREATE INDEX idx_admin_permissions_group ON admin_permissions (group_id);
CREATE INDEX idx_admin_permissions_user  ON admin_permissions (user_id);

-- ── Global blacklist ──────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS blacklist (
    id           BIGSERIAL   PRIMARY KEY,
    user_id      BIGINT      NOT NULL REFERENCES users(id),
    reason       TEXT        NOT NULL,
    banned_by    BIGINT      REFERENCES users(id),
    evidence     TEXT,        -- message hash or screenshot link
    expires_at   TIMESTAMPTZ,
    is_active    BOOLEAN     NOT NULL DEFAULT true,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id)
);

CREATE INDEX idx_blacklist_user     ON blacklist (user_id) WHERE is_active = true;
CREATE INDEX idx_blacklist_active   ON blacklist (is_active, expires_at);

-- ── Per-group warn log ────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS warns (
    id           BIGSERIAL   PRIMARY KEY,
    group_id     BIGINT      NOT NULL REFERENCES groups(id),
    user_id      BIGINT      NOT NULL REFERENCES users(id),
    reason       TEXT        NOT NULL,
    warned_by    BIGINT      REFERENCES users(id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_warns_group_user ON warns (group_id, user_id);

-- ── Audit log (append-only, every action) ────────────────────────────────────
CREATE TABLE IF NOT EXISTS audit_log (
    id           BIGSERIAL   PRIMARY KEY,
    group_id     BIGINT,
    target_id    BIGINT,      -- user the action was taken against
    actor_id     BIGINT,      -- admin or bot that triggered it
    action       TEXT        NOT NULL, -- ban, mute, delete, warn, global_ban, ...
    reason       TEXT,
    metadata     JSONB,       -- extra info: message_id, hash, duration, etc.
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_audit_log_group  ON audit_log (group_id, created_at DESC);
CREATE INDEX idx_audit_log_target ON audit_log (target_id, created_at DESC);
CREATE INDEX idx_audit_log_time   ON audit_log (created_at DESC);

-- ── Managed bots ─────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS bots (
    id           BIGINT      PRIMARY KEY,  -- Telegram bot user_id
    token_hash   TEXT        NOT NULL,     -- SHA256 of token (never store plaintext)
    username     TEXT        NOT NULL,
    is_active    BOOLEAN     NOT NULL DEFAULT true,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ── Bot ↔ Group assignments ───────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS bot_group_assignments (
    bot_id     BIGINT NOT NULL REFERENCES bots(id),
    group_id   BIGINT NOT NULL REFERENCES groups(id),
    PRIMARY KEY (bot_id, group_id)
);
