-- 003_bot_registry.sql's mode CHECK only allowed 'polling'/'webhook' — both
-- Bot-API delivery modes. Plan 090's userbot-pool needs its own row in
-- bots(id) purely to satisfy bot_group_permissions' foreign key (no real
-- Bot-API token/mode applies to a real MTProto user account), found live
-- the first time a userbot tried to join a group: "violates check
-- constraint bots_mode_check".
ALTER TABLE bots DROP CONSTRAINT IF EXISTS bots_mode_check;
ALTER TABLE bots ADD CONSTRAINT bots_mode_check CHECK (mode IN ('polling', 'webhook', 'userbot'));
