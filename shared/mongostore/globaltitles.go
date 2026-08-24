package mongostore

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// globaltitles.go stores a title that follows a person across every group
// the bot serves — one document per user, not a copy inside each group.
//
// Corrected 2026-08-22 at user request ("اگه تنظیم لقب سراسری بود باید جدا
// از گروه ثبت بشه نه داخل گروه چون اون لقب سراسری هست"). /globaltitle used
// to loop over every known group and write the title into each one's
// settings document, which is wrong in four separate ways:
//
//   - a group added later never receives it, so "global" quietly meant
//     "global as of the moment you typed it";
//   - the copy is indistinguishable from a per-group title, so a group's
//     own admin can overwrite it without knowing they did;
//   - clearing it means finding and editing every group again;
//   - every group's settings document grows for a fact that has nothing to
//     do with that group.
//
// One row, read at display time, has none of those properties. A per-group
// title still wins over it — see the resolution order in the command
// handler — because a group that deliberately names someone should not be
// overridden from outside.

const globalTitlesCollection = "global_titles"

// GlobalTitleDoc is one user's fleet-wide title.
type GlobalTitleDoc struct {
	UserID    int64     `bson:"_id"`
	Title     string    `bson:"title"`
	SetBy     int64     `bson:"set_by,omitempty"`
	UpdatedAt time.Time `bson:"updated_at,omitempty"`
}

func (s *Store) globalTitles() *mongo.Collection {
	return s.db.Collection(globalTitlesCollection)
}

// SetGlobalTitle records a fleet-wide title, replacing any previous one.
func (s *Store) SetGlobalTitle(ctx context.Context, userID, setBy int64, title string) error {
	_, err := s.globalTitles().UpdateOne(ctx,
		bson.M{"_id": userID},
		bson.M{"$set": bson.M{"title": title, "set_by": setBy, "updated_at": time.Now().UTC()}},
		options.Update().SetUpsert(true),
	)
	return err
}

// GetGlobalTitle returns a user's fleet-wide title. found is false when the
// user has none — not an error, which is why it is reported separately.
func (s *Store) GetGlobalTitle(ctx context.Context, userID int64) (title string, found bool, err error) {
	var doc GlobalTitleDoc
	err = s.globalTitles().FindOne(ctx, bson.M{"_id": userID}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return doc.Title, doc.Title != "", nil
}

// DeleteGlobalTitle removes a fleet-wide title. Removing one that does not
// exist is not an error — the caller's intent is "this user should have no
// global title", and that is already true.
func (s *Store) DeleteGlobalTitle(ctx context.Context, userID int64) error {
	_, err := s.globalTitles().DeleteOne(ctx, bson.M{"_id": userID})
	return err
}
