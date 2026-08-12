package mongostore

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const groupAdminsCollection = "group_admins"

// GroupAdminEntry is one user's permissions within a group's admin list —
// prog.md §15.2's exact suggested group_admins shape ("one document per
// group, admins: [...]"), not one document per (group, user) pair.
type GroupAdminEntry struct {
	UserID      int64      `bson:"user_id"`
	Permissions int        `bson:"permissions"` // bitmask, see shared/groupsettings.Perm*
	Source      string     `bson:"source"`      // "telegram_promotion" | "delegated" | "creator"
	ExpiresAt   *time.Time `bson:"expires_at,omitempty"`
}

// GroupAdminsDoc is one group's entire admin list — one Mongo document,
// one query, no matter how many admins the group has.
type GroupAdminsDoc struct {
	GroupID   int64             `bson:"_id"`
	Admins    []GroupAdminEntry `bson:"admins"`
	UpdatedAt time.Time         `bson:"updated_at"`
}

// AdminGroupEntry is GetAdminGroups' result shape — GroupsForAdmin needs
// each matched group's admin *entry* for that specific user (to check
// their permission bits/expiry), not just the group id.
type AdminGroupEntry struct {
	GroupID     int64
	Permissions int
	ExpiresAt   *time.Time
}

// GetGroupAdmins returns a group's full admin list. A missing document is
// a normal state (no admins registered yet), not an error.
func (s *Store) GetGroupAdmins(ctx context.Context, groupID int64) ([]GroupAdminEntry, error) {
	var doc GroupAdminsDoc
	err := s.db.Collection(groupAdminsCollection).FindOne(ctx, bson.M{"_id": groupID}).Decode(&doc)
	if err == mongo.ErrNoDocuments {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return doc.Admins, nil
}

// GetAdminGroups is GetGroupAdmins' reverse: every group where userID is a
// registered admin, with that user's own entry from each — the
// private-chat /panel flow's entry point (an admin DMing the bot has no
// group context at all, so this is how it finds which group(s) they're
// even allowed to manage). Indexed on admins.user_id (see EnsureIndexes)
// — a real query now, not the full collection scan the old
// one-document-per-admin shape required.
func (s *Store) GetAdminGroups(ctx context.Context, userID int64) ([]AdminGroupEntry, error) {
	cur, err := s.db.Collection(groupAdminsCollection).Find(ctx, bson.M{"admins.user_id": userID})
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	var docs []GroupAdminsDoc
	if err := cur.All(ctx, &docs); err != nil {
		return nil, err
	}
	out := make([]AdminGroupEntry, 0, len(docs))
	for _, d := range docs {
		for _, a := range d.Admins {
			if a.UserID == userID {
				out = append(out, AdminGroupEntry{GroupID: d.GroupID, Permissions: a.Permissions, ExpiresAt: a.ExpiresAt})
				break
			}
		}
	}
	return out, nil
}

// UpsertGroupAdmin inserts or updates one admin's permissions within a
// group's admin list — a $pull of any existing entry for this user
// followed by a $push of the fresh one (two operations, not one atomic
// step; acceptable since concurrent admin-list syncs for the same group
// are rare/effectively serialized by whichever single service runs them).
func (s *Store) UpsertGroupAdmin(ctx context.Context, groupID int64, entry GroupAdminEntry) error {
	coll := s.db.Collection(groupAdminsCollection)
	if _, err := coll.UpdateOne(ctx,
		bson.M{"_id": groupID},
		bson.M{"$pull": bson.M{"admins": bson.M{"user_id": entry.UserID}}},
	); err != nil {
		return err
	}
	_, err := coll.UpdateOne(ctx,
		bson.M{"_id": groupID},
		bson.M{
			"$push": bson.M{"admins": entry},
			"$set":  bson.M{"updated_at": time.Now().UTC()},
		},
		options.Update().SetUpsert(true),
	)
	return err
}

// RemoveGroupAdmin removes one user's admin entry from a group's list
// (e.g. on Telegram demotion). No error when they weren't an admin to
// begin with — same idempotent-removal convention as the rest of this
// package.
func (s *Store) RemoveGroupAdmin(ctx context.Context, groupID, userID int64) error {
	_, err := s.db.Collection(groupAdminsCollection).UpdateOne(ctx,
		bson.M{"_id": groupID},
		bson.M{
			"$pull": bson.M{"admins": bson.M{"user_id": userID}},
			"$set":  bson.M{"updated_at": time.Now().UTC()},
		},
	)
	return err
}

// EnsureIndexes creates the indexes this package's query shapes depend on
// — idempotent (creating an already-existing index is a no-op), safe to
// call on every startup. This project has no formal Mongo migration
// mechanism (unlike shared/pgstore's SQL migrations), so index creation
// lives here instead.
func (s *Store) EnsureIndexes(ctx context.Context) error {
	_, err := s.db.Collection(groupAdminsCollection).Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "admins.user_id", Value: 1}},
	})
	return err
}
