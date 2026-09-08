package pgstore

import (
	"context"
	"database/sql"
	"errors"
)

// ErrUserbotSlotTaken is RenameUserbotSlot's sentinel for "newSlot already
// names a different existing session row" — slot is userbot_sessions'
// primary key (see db/migrations/029_userbot_sessions.sql's own comment),
// so a rename onto an in-use name is a real unique_violation; this maps
// that into something a caller can check with errors.Is and turn into a
// clear admin-facing message, instead of a raw Postgres constraint error
// string reaching /userbotlogin's reply.
var ErrUserbotSlotTaken = errors.New("pgstore: userbot slot name already in use")

// ErrUserbotNameTaken is SetUserbotName's sentinel for "name already
// belongs to a different account" — name carries its own UNIQUE constraint
// (db/migrations/032_userbot_name_type.sql), entirely separate from slot's
// own primary-key uniqueness; mirrors ErrUserbotSlotTaken's exact pattern.
var ErrUserbotNameTaken = errors.New("pgstore: userbot name already in use")

// userbotsessions.go: services/userbot-pool's encrypted MTProto session
// storage — see db/migrations/029_userbot_sessions.sql. This package never
// sees plaintext session bytes; encryption/decryption happens in
// userbotpool's own dbsession.go before/after these calls.

// UserbotSession is one pool account's encrypted session row.
type UserbotSession struct {
	Slot          string
	UserID        int64 // 0 until the account has logged in at least once
	EncryptedData []byte
	Nonce         []byte
}

// GetUserbotSession returns a slot's stored session, found=false (not an
// error) when no session has ever been saved for it — a brand-new slot
// before its first login.
func (s *Store) GetUserbotSession(ctx context.Context, slot string) (session UserbotSession, found bool, err error) {
	var userID sql.NullInt64
	err = s.db.QueryRowContext(ctx,
		`SELECT slot, user_id, encrypted_data, nonce FROM userbot_sessions WHERE slot = $1`, slot,
	).Scan(&session.Slot, &userID, &session.EncryptedData, &session.Nonce)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return UserbotSession{}, false, nil
		}
		return UserbotSession{}, false, err
	}
	session.UserID = userID.Int64
	return session, true, nil
}

// SaveUserbotSession upserts a slot's encrypted session. userID is 0 until
// the caller knows it (before first login completes) — a subsequent save
// with a real ID updates it in place.
func (s *Store) SaveUserbotSession(ctx context.Context, slot string, userID int64, encryptedData, nonce []byte) error {
	var userIDArg any
	if userID != 0 {
		userIDArg = userID
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO userbot_sessions (slot, user_id, encrypted_data, nonce, updated_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (slot) DO UPDATE SET
			user_id = COALESCE(EXCLUDED.user_id, userbot_sessions.user_id),
			encrypted_data = EXCLUDED.encrypted_data,
			nonce = EXCLUDED.nonce,
			updated_at = now()
	`, slot, userIDArg, encryptedData, nonce)
	return err
}

// RenameUserbotSlot repoints an already-logged-in session's primary key
// from oldSlot to newSlot in place — the command-driven equivalent of the
// manual "UPDATE userbot_sessions SET slot = ... WHERE slot = ..." this
// project ran by hand once (/userbotlogin type <uuid> <name>, plan 090
// follow-up). Callers are expected to have already checked oldSlot exists
// with a completed login (GetUserbotSession) — this only performs the
// rename itself, mapping a primary-key collision on newSlot to
// ErrUserbotSlotTaken instead of a raw Postgres error, and sql.ErrNoRows
// when oldSlot didn't exist to rename (defense in depth: the caller's own
// pre-check should already have caught this).
func (s *Store) RenameUserbotSlot(ctx context.Context, oldSlot, newSlot string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE userbot_sessions SET slot = $2, updated_at = now() WHERE slot = $1`,
		oldSlot, newSlot,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrUserbotSlotTaken
		}
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetUserbotName sets slot's name column (db/migrations/032_userbot_name_
// type.sql) — a genuine per-account label distinct from slot itself, unique
// across every account. Maps a unique_violation to ErrUserbotNameTaken
// (mirroring RenameUserbotSlot's own ErrUserbotSlotTaken handling exactly)
// and sql.ErrNoRows when slot doesn't name an existing session row.
func (s *Store) SetUserbotName(ctx context.Context, slot, name string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE userbot_sessions SET name = $2, updated_at = now() WHERE slot = $1`,
		slot, name,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrUserbotNameTaken
		}
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetUserbotType sets slot's type column (db/migrations/032_userbot_name_
// type.sql) — a non-unique category, many accounts can share one value at
// once (2026-09-01 explicit user correction: "type" is not a unique
// rename target, unlike name/slot), so there is no uniqueness concern here
// at all, just a plain update. sql.ErrNoRows when slot doesn't name an
// existing session row.
func (s *Store) SetUserbotType(ctx context.Context, slot, accountType string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE userbot_sessions SET type = $2, updated_at = now() WHERE slot = $1`,
		slot, accountType,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// FindUserbotSlotsByType returns every slot currently assigned accountType
// — the real "give me all the helper accounts" primitive, since type is
// not unique and many accounts can share it. Empty (nil, nil) when none
// are currently assigned that type, not an error.
func (s *Store) FindUserbotSlotsByType(ctx context.Context, accountType string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT slot FROM userbot_sessions WHERE type = $1 ORDER BY slot`, accountType,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var slots []string
	for rows.Next() {
		var slot string
		if err := rows.Scan(&slot); err != nil {
			return nil, err
		}
		slots = append(slots, slot)
	}
	return slots, rows.Err()
}

// FindUserbotSlotsInGroup returns the slot of every userbot account
// (a bots row with mode='userbot') currently recorded — via
// RecordGroupMembership — as a member of groupID, joined against
// userbot_sessions on user_id (bots.id IS the account's own Telegram user
// id, same identity userbotdetect.go's IsUserbotAccount and
// userbothelper.go's GetUserbotIDInGroup already key off) to resolve each
// one's own slot. Same JOIN shape as store.go's own UserbotPresentInGroup,
// just projecting every matching slot instead of only checking existence
// (2026-09-01 explicit user request: "وقتی پینگ میزنم باید هر تا یوزربات
// که تو اون گروه هست جواب بده" — every userbot actually in that group
// should reply to /ping, not just one resolved by type). Empty (nil, nil)
// when no userbot account is present in groupID, not an error.
func (s *Store) FindUserbotSlotsInGroup(ctx context.Context, groupID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT us.slot
		FROM bot_group_permissions p
		JOIN bots b ON b.id = p.bot_id
		JOIN userbot_sessions us ON us.user_id = b.id
		WHERE b.mode = 'userbot' AND p.group_id = $1
		ORDER BY us.slot
	`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var slots []string
	for rows.Next() {
		var slot string
		if err := rows.Scan(&slot); err != nil {
			return nil, err
		}
		slots = append(slots, slot)
	}
	return slots, rows.Err()
}

// ListAllUserbotSlots returns every account slot that has completed at
// least one login (user_id != 0 — see SaveUserbotSession's own doc
// comment: userID stays 0 until the account's first successful login),
// regardless of its type or which groups it currently belongs to. Backs
// the root-only "join every known userbot account into this group"
// command (2026-09-01 explicit user request: "یه دستور بذار وقتی من
// میزنم همه یوزربات ها بیان تو اون گروه" — a command so every userbot
// joins that group when I run it), which needs the fleet's complete
// account roster, not just accounts sharing one type or already present
// in a given group.
func (s *Store) ListAllUserbotSlots(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT slot FROM userbot_sessions WHERE user_id != 0 ORDER BY slot`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var slots []string
	for rows.Next() {
		var slot string
		if err := rows.Scan(&slot); err != nil {
			return nil, err
		}
		slots = append(slots, slot)
	}
	return slots, rows.Err()
}

// FindUserbotSlotByNameOrUUID resolves identifier — either a real
// slot/UUID or a name (both unique) — to its underlying slot, so admin
// commands (e.g. /userbotlogin type/name) can accept either form
// interchangeably. found=false (not an error) when identifier matches
// neither column.
func (s *Store) FindUserbotSlotByNameOrUUID(ctx context.Context, identifier string) (slot string, found bool, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT slot FROM userbot_sessions WHERE slot = $1 OR name = $1`, identifier,
	).Scan(&slot)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}
	return slot, true, nil
}
