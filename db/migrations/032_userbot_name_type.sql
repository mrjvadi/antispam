-- ── Userbot account name + type (2026-09-01 explicit user correction) ──────
-- Two earlier passes this session conflated "type" with a unique rename
-- target for userbot_sessions.slot, building a whole "evict the previous
-- holder to a fresh slot" swap mechanism on the wrong premise that only one
-- account could ever be a given type. The real model, per the user's own
-- correction: slot (029_userbot_sessions.sql) is the permanent, immutable
-- UUID/container-name identity and never changes; name is a separate,
-- unique, human-assigned label per account; type is a non-unique category
-- (many accounts can share one type at once) selecting that account's
-- capability set — today, exactly one real type exists: "helper".
--
-- Both columns are nullable: every row that exists before this migration
-- (today's single "helper" slot, renamed by hand/by /userbotlogin type in
-- the old flow) has neither set yet, and this migration changes no
-- observable behavior on its own — cmdhandler's userbotlogin.go is the
-- first writer of either column.
ALTER TABLE userbot_sessions ADD COLUMN IF NOT EXISTS name TEXT UNIQUE;
ALTER TABLE userbot_sessions ADD COLUMN IF NOT EXISTS type TEXT;
