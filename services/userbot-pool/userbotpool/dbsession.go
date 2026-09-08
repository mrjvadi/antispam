package userbotpool

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"io"

	"github.com/go-faster/errors"
	"github.com/gotd/td/session"

	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// DBSessionStorage implements session.Storage against Postgres instead of
// a local file (2026-08-30, explicit user request: store sessions in the
// database with encryption, rather than a plain file on a single host's
// disk — a redeploy landing on a different host, or a lost volume, must
// never mean a real re-login). Session bytes are AES-256-GCM encrypted
// before ever reaching pgstore; this is the only place the plaintext
// session exists outside process memory.
//
// slot identifies which pool account this is (USERBOT_ACCOUNT_ID, "default"
// for Phase 0's single account) — not the Telegram user ID, since that
// isn't known until after the first successful login (see
// db/migrations/029_userbot_sessions.sql's own doc comment for why).
type DBSessionStorage struct {
	pg   *pgstore.Store
	slot string
	gcm  cipher.AEAD
}

// NewDBSessionStorage builds a DBSessionStorage. encKeyHex must be exactly
// 64 hex characters (32 bytes, AES-256) — generate with
// `openssl rand -hex 32`, same convention as this project's existing
// GROUPINTEL_HMAC_KEY.
func NewDBSessionStorage(pg *pgstore.Store, slot, encKeyHex string) (*DBSessionStorage, error) {
	key, err := hex.DecodeString(encKeyHex)
	if err != nil {
		return nil, errors.Wrap(err, "USERBOT_SESSION_ENC_KEY must be hex")
	}
	if len(key) != 32 {
		return nil, errors.Errorf("USERBOT_SESSION_ENC_KEY must decode to 32 bytes (got %d) — generate with `openssl rand -hex 32`", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errors.Wrap(err, "aes cipher")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errors.Wrap(err, "gcm")
	}
	return &DBSessionStorage{pg: pg, slot: slot, gcm: gcm}, nil
}

func (d *DBSessionStorage) LoadSession(ctx context.Context) ([]byte, error) {
	row, found, err := d.pg.GetUserbotSession(ctx, d.slot)
	if err != nil {
		return nil, errors.Wrap(err, "load userbot session")
	}
	if !found {
		return nil, session.ErrNotFound
	}
	plain, err := d.gcm.Open(nil, row.Nonce, row.EncryptedData, nil)
	if err != nil {
		return nil, errors.Wrap(err, "decrypt session")
	}
	return plain, nil
}

func (d *DBSessionStorage) StoreSession(ctx context.Context, data []byte) error {
	nonce := make([]byte, d.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return errors.Wrap(err, "generate nonce")
	}
	encrypted := d.gcm.Seal(nil, nonce, data, nil)
	// userID is unknown here (session.Storage's interface carries no
	// identity, only opaque bytes) — 0 preserves whatever the row already
	// has via SaveUserbotSession's own COALESCE; recordUserbotSessionOwner
	// (service.go) fills it in once the account's real ID is resolved.
	return d.pg.SaveUserbotSession(ctx, d.slot, 0, encrypted, nonce)
}

// recordOwner sets the row's user_id once known (right after the first
// successful login resolves Self()) — a plain UPDATE-shaped call through
// the same upsert, reusing whatever encrypted_data/nonce are already
// stored rather than re-deriving them.
func (d *DBSessionStorage) RecordOwner(ctx context.Context, userID int64) error {
	row, found, err := d.pg.GetUserbotSession(ctx, d.slot)
	if err != nil || !found {
		return err
	}
	return d.pg.SaveUserbotSession(ctx, d.slot, userID, row.EncryptedData, row.Nonce)
}
