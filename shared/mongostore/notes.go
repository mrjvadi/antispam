package mongostore

import (
	"context"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const groupNotesCollection = "group_notes"

// NoteDoc is one saved trigger→content pair for a group (Rose's notes /
// DigiAnti's پاسخ‌های خودکار) — retrieved manually via /get, unlike a
// filter which fires automatically.
type NoteDoc struct {
	GroupID   int64     `bson:"group_id"`
	Trigger   string    `bson:"trigger"` // single word, stored lowercase
	Content   string    `bson:"content"`
	SetBy     int64     `bson:"set_by"`
	UpdatedAt time.Time `bson:"updated_at"`
}

// SaveNote inserts or overwrites a group's trigger→content pair.
func (s *Store) SaveNote(ctx context.Context, groupID int64, trigger, content string, setBy int64) error {
	trigger = strings.ToLower(strings.TrimSpace(trigger))
	_, err := s.db.Collection(groupNotesCollection).ReplaceOne(
		ctx,
		bson.M{"group_id": groupID, "trigger": trigger},
		NoteDoc{GroupID: groupID, Trigger: trigger, Content: content, SetBy: setBy, UpdatedAt: time.Now().UTC()},
		options.Replace().SetUpsert(true),
	)
	return err
}

// GetNote returns a note's content. found is false (not an error) when no
// note with that trigger has ever been saved.
func (s *Store) GetNote(ctx context.Context, groupID int64, trigger string) (content string, found bool, err error) {
	trigger = strings.ToLower(strings.TrimSpace(trigger))
	var doc NoteDoc
	err = s.db.Collection(groupNotesCollection).FindOne(ctx, bson.M{"group_id": groupID, "trigger": trigger}).Decode(&doc)
	if err == mongo.ErrNoDocuments {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return doc.Content, true, nil
}

// DeleteNote removes a note. No error when it didn't exist.
func (s *Store) DeleteNote(ctx context.Context, groupID int64, trigger string) error {
	trigger = strings.ToLower(strings.TrimSpace(trigger))
	_, err := s.db.Collection(groupNotesCollection).DeleteOne(ctx, bson.M{"group_id": groupID, "trigger": trigger})
	return err
}

// ListNotes returns every note saved for a group — backs /notes.
func (s *Store) ListNotes(ctx context.Context, groupID int64) ([]NoteDoc, error) {
	cur, err := s.db.Collection(groupNotesCollection).Find(ctx, bson.M{"group_id": groupID})
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	var docs []NoteDoc
	if err := cur.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}
