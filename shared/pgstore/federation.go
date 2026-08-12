package pgstore

import (
	"context"
	"database/sql"
	"time"
)

// Federation is one row of federations — an opt-in network of groups with
// its own owner/admins/ban list, independent of this bot deployment's own
// global blacklist (plan 008 §10).
type Federation struct {
	ID        int64
	Name      string
	OwnerID   int64
	CreatedAt time.Time
	UpdatedAt time.Time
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

// CreateFederation makes a new federation owned by ownerID and returns its id.
func (s *Store) CreateFederation(ctx context.Context, name string, ownerID int64) (int64, error) {
	if err := s.UpsertUser(ctx, ownerID, "", "", "", false); err != nil {
		return 0, err
	}
	var id int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO federations (name, owner_id) VALUES ($1, $2) RETURNING id
	`, name, ownerID).Scan(&id)
	return id, err
}

// RenameFederation is owner-only — the caller must have already verified
// fedID's owner_id == the requesting user before calling this.
func (s *Store) RenameFederation(ctx context.Context, fedID int64, newName string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE federations SET name = $2, updated_at = now() WHERE id = $1`, fedID, newName)
	return err
}

// GetFederation returns nil, nil for an unknown id — not an error.
func (s *Store) GetFederation(ctx context.Context, fedID int64) (*Federation, error) {
	var f Federation
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, owner_id, created_at, updated_at FROM federations WHERE id = $1
	`, fedID).Scan(&f.ID, &f.Name, &f.OwnerID, &f.CreatedAt, &f.UpdatedAt)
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
		SELECT f.id, f.name, f.owner_id, f.created_at, f.updated_at
		FROM federations f JOIN federation_groups fg ON fg.federation_id = f.id
		WHERE fg.group_id = $1
	`, groupID).Scan(&f.ID, &f.Name, &f.OwnerID, &f.CreatedAt, &f.UpdatedAt)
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
