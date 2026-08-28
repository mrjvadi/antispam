package pgstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/lib/pq"
)

// Federation is one row of federations — an opt-in network of groups with
// its own owner/admins/ban list, independent of this bot deployment's own
// global blacklist (plan 008 §10).
type Federation struct {
	ID        int64
	Name      string
	OwnerID   int64
	// PublicID is the random ~10-character code shown to users by
	// /newfed and /fedinfo, and typed into /joinfed — added in response
	// to direct user feedback that the bare sequential ID (federations.id
	// itself, unchanged and still every FK's real target) read as a toy
	// counter ("شناسه: [ 1 ]"). Never used for anything internal — every
	// FK relationship and every internal Go signature still keys on ID.
	PublicID  string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// federationPublicIDAlphabet deliberately excludes 0/O/1/l/I — characters
// that are easy to mis-copy from a Telegram message (this code is meant
// to be typed by hand into /joinfed on a phone keyboard).
const federationPublicIDAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz"

// federationPublicIDLength matches the "۱۰ کاراکتری" (10-character) length
// the user explicitly asked for.
const federationPublicIDLength = 10

// federationPublicIDMaxAttempts bounds the collision-retry loop below —
// at 56^10 possible codes a real collision is astronomically unlikely, so
// this only protects against a broken RNG looping forever.
const federationPublicIDMaxAttempts = 10

// errFederationPublicIDCollision is the sentinel an insert-attempt
// callback returns to tell generateUniqueFederationPublicID "this code is
// taken, generate another and retry" — isUniqueViolation maps a real
// Postgres unique_violation to it in production; tests inject it directly
// so the retry loop itself is fully testable without a live database.
var errFederationPublicIDCollision = errors.New("pgstore: federation public_id collision")

// newFederationPublicID returns one random federationPublicIDLength-byte
// code drawn from federationPublicIDAlphabet using a CSPRNG (crypto/rand
// — this codebase's own convention for anything that must not be
// guessable, see shared/models.NewEventEnvelope).
func newFederationPublicID() (string, error) {
	alphabetLen := big.NewInt(int64(len(federationPublicIDAlphabet)))
	b := make([]byte, federationPublicIDLength)
	for i := range b {
		n, err := rand.Int(rand.Reader, alphabetLen)
		if err != nil {
			return "", fmt.Errorf("pgstore: generating federation public_id: %w", err)
		}
		b[i] = federationPublicIDAlphabet[n.Int64()]
	}
	return string(b), nil
}

// generateUniqueFederationPublicID generates a candidate code and calls
// attempt with it, retrying with a fresh code whenever attempt reports a
// collision (errFederationPublicIDCollision), up to
// federationPublicIDMaxAttempts times. Any other error from attempt is
// returned immediately, unretried. Factored out of CreateFederation so
// the retry behavior itself can be unit-tested with a fake attempt
// callback, without a live Postgres unique constraint.
func generateUniqueFederationPublicID(attempt func(code string) error) (string, error) {
	var lastErr error
	for i := 0; i < federationPublicIDMaxAttempts; i++ {
		code, err := newFederationPublicID()
		if err != nil {
			return "", err
		}
		err = attempt(code)
		if err == nil {
			return code, nil
		}
		if !errors.Is(err, errFederationPublicIDCollision) {
			return "", err
		}
		lastErr = err
	}
	return "", fmt.Errorf("pgstore: could not generate a unique federation public_id after %d attempts: %w", federationPublicIDMaxAttempts, lastErr)
}

// isUniqueViolation reports whether err is a Postgres unique_violation
// (SQLSTATE 23505) — lib/pq is this codebase's own driver (see
// shared/pgstore/store.go's `_ "github.com/lib/pq"` import).
func isUniqueViolation(err error) bool {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		return pqErr.Code == "23505"
	}
	return false
}

type FederationAdmin struct {
	FederationID int64
	UserID       int64
	Permissions  int
	AddedBy      int64
	CreatedAt    time.Time
}

type FederationBan struct {
	ID           int64
	FederationID int64
	UserID       int64
	Reason       string
	ActorID      int64
	Status       string // "active" | "revoked"
	CreatedAt    time.Time
	RevokedAt    *time.Time
}

// CreateFederation makes a new federation owned by ownerID and returns its
// internal id (never shown to a user — every FK still keys on it) and its
// randomly-generated public_id (what /newfed actually displays and what
// /joinfed expects back, see GetFederationByPublicID).
func (s *Store) CreateFederation(ctx context.Context, name string, ownerID int64) (int64, string, error) {
	if err := s.UpsertUser(ctx, ownerID, "", "", "", false); err != nil {
		return 0, "", err
	}
	var id int64
	publicID, err := generateUniqueFederationPublicID(func(code string) error {
		insertErr := s.db.QueryRowContext(ctx, `
			INSERT INTO federations (name, owner_id, public_id) VALUES ($1, $2, $3) RETURNING id
		`, name, ownerID, code).Scan(&id)
		if insertErr != nil && isUniqueViolation(insertErr) {
			return errFederationPublicIDCollision
		}
		return insertErr
	})
	if err != nil {
		return 0, "", err
	}
	return id, publicID, nil
}

// RenameFederation is owner-only — the caller must have already verified
// fedID's owner_id == the requesting user before calling this.
func (s *Store) RenameFederation(ctx context.Context, fedID int64, newName string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE federations SET name = $2, updated_at = now() WHERE id = $1`, fedID, newName)
	return err
}

// GetFederation returns nil, nil for an unknown internal id — not an
// error. Internal-id lookup only; a user-typed code goes through
// GetFederationByPublicID instead.
func (s *Store) GetFederation(ctx context.Context, fedID int64) (*Federation, error) {
	var f Federation
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, owner_id, public_id, created_at, updated_at FROM federations WHERE id = $1
	`, fedID).Scan(&f.ID, &f.Name, &f.OwnerID, &f.PublicID, &f.CreatedAt, &f.UpdatedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &f, nil
}

// GetFederationByPublicID resolves the random code /joinfed's caller
// typed in (what /newfed and /fedinfo actually display) back to the real
// federation row — returns nil, nil for an unknown code, not an error,
// same convention as GetFederation.
func (s *Store) GetFederationByPublicID(ctx context.Context, publicID string) (*Federation, error) {
	var f Federation
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, owner_id, public_id, created_at, updated_at FROM federations WHERE public_id = $1
	`, publicID).Scan(&f.ID, &f.Name, &f.OwnerID, &f.PublicID, &f.CreatedAt, &f.UpdatedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &f, nil
}

// GetFederationForGroup returns nil, nil when groupID isn't in any
// federation — a group can be a member of at most one at a time (plan 008
// §10's `/leavefed` takes no federation argument, implying exactly one).
func (s *Store) GetFederationForGroup(ctx context.Context, groupID int64) (*Federation, error) {
	var f Federation
	err := s.db.QueryRowContext(ctx, `
		SELECT f.id, f.name, f.owner_id, f.public_id, f.created_at, f.updated_at
		FROM federations f JOIN federation_groups fg ON fg.federation_id = f.id
		WHERE fg.group_id = $1
	`, groupID).Scan(&f.ID, &f.Name, &f.OwnerID, &f.PublicID, &f.CreatedAt, &f.UpdatedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &f, nil
}

// JoinFederation makes groupID a member of fedID — first leaving whatever
// federation it was previously in (a group belongs to at most one), inside
// one transaction so a crash mid-switch can't leave the group in both or
// neither.
func (s *Store) JoinFederation(ctx context.Context, fedID, groupID, joinedBy int64) error {
	if err := s.UpsertGroup(ctx, groupID, "", ""); err != nil {
		return err
	}
	if joinedBy != 0 {
		if err := s.UpsertUser(ctx, joinedBy, "", "", "", false); err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM federation_groups WHERE group_id = $1`, groupID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO federation_groups (federation_id, group_id, joined_by) VALUES ($1, $2, $3)
	`, fedID, groupID, nullInt64(joinedBy)); err != nil {
		return err
	}
	return tx.Commit()
}

// LeaveFederation removes groupID from whatever federation it's in —
// no-op, not an error, if it wasn't in one.
func (s *Store) LeaveFederation(ctx context.Context, groupID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM federation_groups WHERE group_id = $1`, groupID)
	return err
}

// ListFederationGroupIDs backs fban fan-out — paused groups (enforcement
// paused without leaving the federation, plan 008 §10) are excluded.
func (s *Store) ListFederationGroupIDs(ctx context.Context, fedID int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT group_id FROM federation_groups WHERE federation_id = $1 AND NOT paused
	`, fedID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// CountFederationGroups backs /fedinfo.
func (s *Store) CountFederationGroups(ctx context.Context, fedID int64) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM federation_groups WHERE federation_id = $1`, fedID).Scan(&n)
	return n, err
}

// AddFederationAdmin — idempotent (re-adding an existing admin just
// refreshes added_by/created_at, matching this codebase's other ON
// CONFLICT DO UPDATE upsert conventions).
func (s *Store) AddFederationAdmin(ctx context.Context, fedID, userID, addedBy int64) error {
	if err := s.UpsertUser(ctx, userID, "", "", "", false); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO federation_admins (federation_id, user_id, added_by) VALUES ($1, $2, $3)
		ON CONFLICT (federation_id, user_id) DO UPDATE SET added_by = EXCLUDED.added_by
	`, fedID, userID, nullInt64(addedBy))
	return err
}

func (s *Store) RemoveFederationAdmin(ctx context.Context, fedID, userID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM federation_admins WHERE federation_id = $1 AND user_id = $2`, fedID, userID)
	return err
}

func (s *Store) ListFederationAdmins(ctx context.Context, fedID int64) ([]FederationAdmin, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT federation_id, user_id, permissions, added_by, created_at
		FROM federation_admins WHERE federation_id = $1 ORDER BY created_at
	`, fedID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FederationAdmin
	for rows.Next() {
		var a FederationAdmin
		var addedBy *int64
		if err := rows.Scan(&a.FederationID, &a.UserID, &a.Permissions, &addedBy, &a.CreatedAt); err != nil {
			return nil, err
		}
		if addedBy != nil {
			a.AddedBy = *addedBy
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// IsFederationAdmin reports whether userID can manage fedID — the owner
// always counts, even if never explicitly added to federation_admins.
func (s *Store) IsFederationAdmin(ctx context.Context, fedID, userID int64) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM federations WHERE id = $1 AND owner_id = $2
			UNION
			SELECT 1 FROM federation_admins WHERE federation_id = $1 AND user_id = $2
		)
	`, fedID, userID).Scan(&exists)
	return exists, err
}

// FBan upserts an active federation ban (re-fbanning an already-banned
// user refreshes reason/actor rather than erroring — idempotent, plan 008
// §10's "هر action per-group idempotent باشد" extended to the federation
// ban record itself).
func (s *Store) FBan(ctx context.Context, fedID, userID, actorID int64, reason string) error {
	if err := s.UpsertUser(ctx, userID, "", "", "", false); err != nil {
		return err
	}
	if actorID != 0 {
		if err := s.UpsertUser(ctx, actorID, "", "", "", false); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO federation_bans (federation_id, user_id, reason, actor_id, status, created_at)
		VALUES ($1, $2, $3, $4, 'active', now())
		ON CONFLICT (federation_id, user_id) WHERE status = 'active' DO UPDATE SET
			reason = EXCLUDED.reason, actor_id = EXCLUDED.actor_id, created_at = now()
	`, fedID, userID, nullString(reason), nullInt64(actorID))
	return err
}

// UnFBan revokes an active ban — no-op, not an error, if none was active.
func (s *Store) UnFBan(ctx context.Context, fedID, userID int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE federation_bans SET status = 'revoked', revoked_at = now()
		WHERE federation_id = $1 AND user_id = $2 AND status = 'active'
	`, fedID, userID)
	return err
}

func (s *Store) IsFederationBanned(ctx context.Context, fedID, userID int64) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM federation_bans WHERE federation_id = $1 AND user_id = $2 AND status = 'active')
	`, fedID, userID).Scan(&exists)
	return exists, err
}

func (s *Store) ListFederationBans(ctx context.Context, fedID int64, limit int) ([]FederationBan, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, federation_id, user_id, reason, actor_id, status, created_at, revoked_at
		FROM federation_bans WHERE federation_id = $1 AND status = 'active'
		ORDER BY created_at DESC LIMIT $2
	`, fedID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FederationBan
	for rows.Next() {
		var b FederationBan
		var reason *string
		var actorID *int64
		if err := rows.Scan(&b.ID, &b.FederationID, &b.UserID, &reason, &actorID, &b.Status, &b.CreatedAt, &b.RevokedAt); err != nil {
			return nil, err
		}
		if reason != nil {
			b.Reason = *reason
		}
		if actorID != nil {
			b.ActorID = *actorID
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
