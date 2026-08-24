package mongostore

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// userprefs.go stores per-*user* preferences, as opposed to every other
// settings collection here, which is per-group.
//
// Added 2026-08-21 for the private-chat /start flow: a user DMs the bot,
// picks a language once, and every later private reply uses it. A group's
// own Settings.Language cannot answer this — a private chat has no group,
// and the same person may well admin groups in different languages.
//
// Deliberately its own tiny collection rather than a field bolted onto an
// existing per-group document: the key space is different (user id, not
// group id), and merging them would mean a user's language lived in
// whichever group document happened to be written last.

// userPrefsCollection is the Mongo collection name.
const userPrefsCollection = "user_prefs"

// UserPrefsDoc is one user's private-chat preferences.
type UserPrefsDoc struct {
	UserID int64 `bson:"_id"`
	// Language is a locale.Lang value ("fa"/"en"). Empty means the user has
	// never chosen one — which is exactly what /start tests to decide
	// between showing the language picker and going straight to the
	// welcome.
	Language string `bson:"language,omitempty"`
	// FirstSeenAt records the first /start, so "has this user onboarded"
	// stays answerable even if a future release adds a language default
	// that would otherwise make Language non-empty for everyone.
	FirstSeenAt time.Time `bson:"first_seen_at,omitempty"`
	UpdatedAt   time.Time `bson:"updated_at,omitempty"`
}

func (s *Store) userPrefs() *mongo.Collection {
	return s.db.Collection(userPrefsCollection)
}

// GetUserPrefs returns a user's stored preferences. found is false when the
// user has never started the bot — not an error, which is why it is
// reported separately rather than as mongo.ErrNoDocuments.
func (s *Store) GetUserPrefs(ctx context.Context, userID int64) (UserPrefsDoc, bool, error) {
	var doc UserPrefsDoc
	err := s.userPrefs().FindOne(ctx, bson.M{"_id": userID}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return UserPrefsDoc{}, false, nil
	}
	if err != nil {
		return UserPrefsDoc{}, false, err
	}
	return doc, true, nil
}

// SetUserLanguage records a user's chosen private-chat language, creating
// the document on first use. FirstSeenAt is written only on insert
// ($setOnInsert) so re-picking a language later never rewrites when this
// user first arrived.
func (s *Store) SetUserLanguage(ctx context.Context, userID int64, lang string) error {
	now := time.Now().UTC()
	_, err := s.userPrefs().UpdateOne(ctx,
		bson.M{"_id": userID},
		bson.M{
			"$set":         bson.M{"language": lang, "updated_at": now},
			"$setOnInsert": bson.M{"first_seen_at": now},
		},
		options.Update().SetUpsert(true),
	)
	return err
}

// MarkUserSeen records a user's first contact without setting a language —
// used when /start is answered with the picker, so the arrival is recorded
// even if they never press a button.
func (s *Store) MarkUserSeen(ctx context.Context, userID int64) error {
	now := time.Now().UTC()
	_, err := s.userPrefs().UpdateOne(ctx,
		bson.M{"_id": userID},
		bson.M{"$setOnInsert": bson.M{"first_seen_at": now}},
		options.Update().SetUpsert(true),
	)
	return err
}
