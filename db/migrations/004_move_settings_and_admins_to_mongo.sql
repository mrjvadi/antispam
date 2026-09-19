-- ── Move per-group settings and admin permissions to MongoDB ─────────────────
-- Per prog.md (project architecture spec): MongoDB is the source of truth for
-- flexible per-group configuration (`group_settings`) and per-group admin
-- permissions (`group_admins`); Postgres must not hold per-group settings,
-- not even as a JSONB blob. `groups` becomes bare identity/registration only.
--
-- This replaces two abandoned/superseded attempts: (1) a JSONB `settings`
-- column on `groups` (never applied anywhere — no live deployment exists
-- yet), and (2) the original per-column settings from 001_initial_schema.sql.
-- Neither survives; `shared/mongostore` + `shared/groupsettings` own this
-- data now, cached in Redis via a versioned Group Snapshot.

DROP FUNCTION IF EXISTS is_admin(BIGINT, BIGINT, INT);
DROP TABLE IF EXISTS admin_permissions;

ALTER TABLE groups
    DROP COLUMN IF EXISTS anti_spam_enabled,
    DROP COLUMN IF EXISTS nsfw_scan_enabled,
    DROP COLUMN IF EXISTS cross_group_enabled,
    DROP COLUMN IF EXISTS flood_max_msgs,
    DROP COLUMN IF EXISTS flood_window_secs,
    DROP COLUMN IF EXISTS max_links_allowed,
    DROP COLUMN IF EXISTS warn_limit;

-- `groups` now holds only: id, title, username, created_at, updated_at.
