package pgstore

import "context"

// BotGroupPermission is the stable, historical record of a bot's Telegram
// admin rights inside one group — the durable source shared/botregistry's
// Redis-cached candidate list is rebuilt from on a cache miss.
type BotGroupPermission struct {
	BotID       int64
	GroupID     int64
	CanBan      bool
	CanMute     bool
	CanDelete   bool
	CanRestrict bool
}

// UpsertBotGroupPermission records (or updates) a bot's Telegram admin rights
// in a group — called when the bot's own membership/promotion event arrives.
func (s *Store) UpsertBotGroupPermission(ctx context.Context, p BotGroupPermission) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO bot_group_permissions (bot_id, group_id, can_ban, can_mute, can_delete, can_restrict)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (bot_id, group_id) DO UPDATE SET
			can_ban = EXCLUDED.can_ban, can_mute = EXCLUDED.can_mute,
			can_delete = EXCLUDED.can_delete, can_restrict = EXCLUDED.can_restrict
	`, p.BotID, p.GroupID, p.CanBan, p.CanMute, p.CanDelete, p.CanRestrict)
	return err
}

// RemoveBotGroupPermission deletes a bot's membership record for a group —
// called when the bot is removed/kicked from the group.
func (s *Store) RemoveBotGroupPermission(ctx context.Context, botID, groupID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM bot_group_permissions WHERE bot_id = $1 AND group_id = $2`, botID, groupID)
	return err
}

// ListDistinctGroupIDs returns every group ID any bot has ever recorded a
// membership/promotion event for — independent of whether /setup was ever
// run there. 2026-08-25 fix ("من همه‌ی گروه‌ها رو نمی‌بینم"): /superpanel's
// group picker previously sourced its list purely from
// groupsettings.ListAllGroupIDs (Mongo group_settings docs, only created
// by /setup), so a group the bot was added to but where an admin never
// typed /setup — plausible fleet-wide after the earlier ransomware/DB-wipe
// incident forced re-setup everywhere — was invisible to a root admin
// even though the bot is actively a member. bot_group_permissions is
// written the moment the bot's own membership/promotion event arrives,
// making it the more complete "does the bot know this group exists" source.
func (s *Store) ListDistinctGroupIDs(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT group_id FROM bot_group_permissions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// GetBotGroupPermissions returns every bot's recorded permissions for a
// group — the candidate list shared/botregistry caches in Redis.
func (s *Store) GetBotGroupPermissions(ctx context.Context, groupID int64) ([]BotGroupPermission, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT bot_id, group_id, can_ban, can_mute, can_delete, can_restrict
		FROM bot_group_permissions WHERE group_id = $1
	`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []BotGroupPermission
	for rows.Next() {
		var p BotGroupPermission
		if err := rows.Scan(&p.BotID, &p.GroupID, &p.CanBan, &p.CanMute, &p.CanDelete, &p.CanRestrict); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
