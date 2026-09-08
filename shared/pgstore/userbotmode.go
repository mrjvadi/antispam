package pgstore

import (
	"context"
	"database/sql"
	"errors"
)

// ListUserbotAccountIDs returns the Telegram user id of every bots row
// registered with mode='userbot' (services/userbot-pool's own real MTProto
// accounts, upserted via UpsertBotRegistry — see store.go's
// UserbotPresentInGroup for the same mode='userbot' convention used
// elsewhere). Used by message-analyzer to build its in-memory
// userbot-immunity cache (msganalyzer's isUserbotAccount): those accounts
// are the project's own infrastructure, members of every group this bot
// moderates, and must never be flagged/banned/muted by the automated Rule
// Engine — see analyzer.go's isExempt/isVIP/isGroupAdmin call sites, which
// isUserbotAccount is OR'd into at every one of them.
func (s *Store) ListUserbotAccountIDs(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM bots WHERE mode = 'userbot'`)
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

// GetBotMode returns botID's current bots.mode ("polling"/"webhook"/
// "userbot"), found=false if no such row exists.
//
// Added 2026-09-04 for services/userbot-pool/cmd/simulate — the live
// end-to-end test harness needs to temporarily strip a real userbot
// account's Rule-Engine immunity (ListUserbotAccountIDs above filters on
// exactly this column) to test locks as an ordinary member would
// experience them, then restore the account's real mode afterward. See
// SetBotMode's own doc comment for why this is safer than deleting the
// row outright.
func (s *Store) GetBotMode(ctx context.Context, botID int64) (mode string, found bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT mode FROM bots WHERE id = $1`, botID).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return mode, err == nil, err
}

// SetBotMode updates botID's bots.mode in place. Deliberately an UPDATE,
// never a delete-and-reinsert: bots.id carries a foreign key from
// bot_group_permissions.bot_id, so removing the row would cascade into a
// much bigger, riskier restore than flipping one column back afterward —
// found live 2026-09-03 while designing the safest way to run this exact
// test. mode must already satisfy the bots_mode_check constraint
// ('polling'/'webhook'/'userbot') — an invalid value surfaces as the
// database's own constraint-violation error, not a silent no-op.
func (s *Store) SetBotMode(ctx context.Context, botID int64, mode string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE bots SET mode = $2 WHERE id = $1`, botID, mode)
	return err
}
