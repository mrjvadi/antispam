package mongostore

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const superAdminsCollection = "super_admins"

// SuperAdminDoc is one bot-owner/developer admin granted by an existing
// root admin (SUPER_ADMIN_IDS, env-config, never stored here) — see
// services/command-handler/cmdhandler/superpanel.go. Only the root tier
// can grant/revoke this collection's entries; a DB-stored admin cannot
// grant another.
type SuperAdminDoc struct {
	UserID  int64     `bson:"_id"`
	AddedBy int64     `bson:"added_by"`
	AddedAt time.Time `bson:"added_at"`
}

// IsSuperAdmin reports whether userID has been granted super-admin status
// via /addsuperadmin — the root env tier is checked separately, this
// package has no notion of it.
func (s *Store) IsSuperAdmin(ctx context.Context, userID int64) (bool, error) {
	err := s.db.Collection(superAdminsCollection).FindOne(ctx, bson.M{"_id": userID}).Err()
	if err == mongo.ErrNoDocuments {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// AddSuperAdmin grants userID super-admin status, or refreshes who granted
// it if already present.
func (s *Store) AddSuperAdmin(ctx context.Context, userID, addedBy int64) error {
	_, err := s.db.Collection(superAdminsCollection).ReplaceOne(
		ctx,
		bson.M{"_id": userID},
		SuperAdminDoc{UserID: userID, AddedBy: addedBy, AddedAt: time.Now().UTC()},
		options.Replace().SetUpsert(true),
	)
	return err
}

// RemoveSuperAdmin revokes userID's super-admin status. No error when they
// weren't one to begin with — same idempotent-removal convention as
// exemptions.go's RemoveExemption.
func (s *Store) RemoveSuperAdmin(ctx context.Context, userID int64) error {
	_, err := s.db.Collection(superAdminsCollection).DeleteOne(ctx, bson.M{"_id": userID})
	return err
}

// ListSuperAdmins returns every DB-granted super admin, most recently
// added first — backs /superpanel's own admin-list screen. The root env
// tier never appears here (it isn't stored).
func (s *Store) ListSuperAdmins(ctx context.Context) ([]SuperAdminDoc, error) {
	cur, err := s.db.Collection(superAdminsCollection).Find(ctx,
		bson.M{},
		options.Find().SetSort(bson.M{"added_at": -1}),
	)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	var docs []SuperAdminDoc
	if err := cur.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}
