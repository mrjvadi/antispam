package pgstore

import "context"

// IsUserbotAccount reports whether userID is one of this project's own
// services/userbot-pool accounts — a bots row with mode='userbot', the
// same convention ListUserbotAccountIDs (userbotmode.go) and
// GetUserbotIDInGroup (userbothelper.go) already use.
//
// Added for events-manager's handleJoin (manager.go): a userbot account is
// a real MTProto user, so Telegram's own new_chat_members entry for it
// reports is_bot: false, just like an ordinary human joining — this is
// the one cheap check that tells the two apart, so the join can be
// diverted away from the normal human pipeline (welcome/captcha/join-
// gate/blacklist/sybil-detection) into an auto-promote-and-tag path
// instead of treating this project's own infrastructure as a real member.
//
// A direct query, not cached like isBlacklisted's Redis cache-aside layer
// in events-manager — joins are rare compared to messages, so a one-off
// round trip per join needs no caching.
func (s *Store) IsUserbotAccount(ctx context.Context, userID int64) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bots WHERE id = $1 AND mode = 'userbot')`, userID).Scan(&exists)
	if err != nil {
		return false, err
	}
	return exists, nil
}
