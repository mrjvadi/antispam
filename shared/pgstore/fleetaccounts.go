package pgstore

import (
	"context"
	"database/sql"
	"errors"
)

// IsFleetAccount reports whether userID is one of this fleet's own
// identities — any row in `bots`, regardless of mode. That covers both:
//
//   - a services/userbot-pool real MTProto account (mode='userbot', the
//     same rows IsUserbotAccount/ListUserbotAccountIDs already check), and
//   - this fleet's own Bot-API bot(s) themselves (mode='polling'/'webhook')
//     — a moderation command accidentally resolving its target to the
//     bot's own numeric user id (e.g. a bad reply-target resolution) must
//     be caught here too, not just userbot accounts.
//
// A single SELECT EXISTS covers both cases in one query: the `bots` table
// already holds every fleet identity, Bot-API bots and userbot accounts
// alike, regardless of mode (see UpsertBotRegistry in store.go, and
// userbotpool/service.go's own call into it with mode="userbot"). This is
// deliberately the exact same query IsKnownBot (store.go) already runs —
// IsKnownBot exists for a different caller (events-manager's "is this
// third-party bot actually one of ours" self-ban guard) but the underlying
// fact is identical, so this just reuses it rather than duplicating the
// SQL under a second name.
//
// Added for command-handler's moderation-command guards (ban/kick/mute/
// warn/global-ban/global-mute): checked on the resolved target right
// before an ActionRequest would be published, so a fleet account can never
// be moderated by an admin's (or an auto-escalation's) mistaken target
// resolution.
func (s *Store) IsFleetAccount(ctx context.Context, userID int64) (bool, error) {
	return s.IsKnownBot(ctx, userID)
}

// GetFleetAccountTag returns a fleet account's stored custom_title (the
// bots.custom_title column, db/migrations/031_bots_custom_title.sql),
// found=false when the row doesn't exist or exists with no tag set (NULL
// or empty) — the caller (events-manager's handleUserbotJoin) is expected
// to fall back to its own hardcoded default in either case.
func (s *Store) GetFleetAccountTag(ctx context.Context, botID int64) (tag string, found bool, err error) {
	var raw sql.NullString
	err = s.db.QueryRowContext(ctx, `SELECT custom_title FROM bots WHERE id = $1`, botID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return raw.String, raw.Valid && raw.String != "", nil
}

// SetFleetAccountTag stores tag as a fleet account's custom_title — set
// via "/userbotlogin type <uuid> <name>" (userbotlogin.go's
// handleUserbotloginType) using the type name itself (capitalized) as the
// tag, since only one type ("helper" → "Helper") exists today. A no-op
// (0 rows affected) when botID isn't a known bots row — the caller already
// has a fresh session/account id by construction, so this is defense in
// depth, not an expected path.
func (s *Store) SetFleetAccountTag(ctx context.Context, botID int64, tag string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE bots SET custom_title = $2 WHERE id = $1`, botID, tag)
	return err
}
