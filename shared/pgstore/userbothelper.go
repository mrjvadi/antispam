package pgstore

import (
	"context"
	"database/sql"
	"errors"
)

// GetUserbotIDInGroup returns the Telegram user id of a userbot account
// (a bots row with mode='userbot', see services/userbot-pool's own
// UpsertBotRegistry) recorded — via RecordGroupMembership — as a member of
// groupID, if any. found is false when no userbot account has ever joined
// this group.
//
// Added for cmdhandler's /installhelper (services/command-handler/
// cmdhandler/installhelper.go): after asking the userbot to join a group
// via the "join_invite" agent op, the handler needs the joined account's
// own numeric Telegram user id to promote it (models.ActionPromote) — the
// join_invite response itself only carries group_id/title/is_admin (what
// the join found), not the account's own id, and this is already recorded
// here by the same join, so extending that op's payload for one caller's
// convenience isn't needed. Same JOIN shape as UserbotPresentInGroup,
// just projecting bot_id instead of only checking existence.
//
// Answers only "some userbot," not "which slot" — same caveat
// UserbotPresentInGroup's own doc comment already states: nothing yet
// persists a bot_id -> slot mapping for when a second account exists, and
// every caller today (installhelper included) assumes the single
// "default" services/userbot-pool slot.
func (s *Store) GetUserbotIDInGroup(ctx context.Context, groupID int64) (userbotID int64, found bool, err error) {
	err = s.db.QueryRowContext(ctx, `
		SELECT b.id FROM bot_group_permissions p
		JOIN bots b ON b.id = p.bot_id
		WHERE b.mode = 'userbot' AND p.group_id = $1
		LIMIT 1
	`, groupID).Scan(&userbotID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return userbotID, true, nil
}
