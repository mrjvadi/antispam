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
