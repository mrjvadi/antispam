package mongostore

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const globalFeaturesCollection = "global_features"

// globalFeaturesDocID is the single well-known document holding the
// fleet-wide switches. One document rather than one per feature: the whole
// set is always read together (see shared/features' cache), so a single
// read is both simpler and atomic.
const globalFeaturesDocID = "features"

// GlobalFeaturesDoc stores only the DISABLED features, never the enabled
// ones. That inversion is deliberate: a feature added to the catalog in a
// later release is then automatically on for everyone without a
// migration, and an operator's stored decisions stay a short, readable
// list of exceptions rather than a snapshot that silently goes stale.
type GlobalFeaturesDoc struct {
	ID        string    `bson:"_id"`
	Disabled  []string  `bson:"disabled"`
	UpdatedAt time.Time `bson:"updated_at"`
	UpdatedBy int64     `bson:"updated_by,omitempty"`
}

// GetDisabledFeatures returns the currently switched-off feature ids. A
// missing document means nothing has ever been switched off, which is the
// normal state and not an error.
func (s *Store) GetDisabledFeatures(ctx context.Context) ([]string, error) {
	var doc GlobalFeaturesDoc
	err := s.db.Collection(globalFeaturesCollection).
		FindOne(ctx, bson.M{"_id": globalFeaturesDocID}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return doc.Disabled, nil
}

// SetGlobalFeatureDisabled adds or removes one feature from the disabled
// set. Uses $addToSet/$pull so two operators toggling different features
// at once cannot clobber each other's change, which a read-modify-write
// of the whole array would.
func (s *Store) SetGlobalFeatureDisabled(ctx context.Context, featureID string, disabled bool, actorID int64) error {
	op := "$pull"
	if disabled {
		op = "$addToSet"
	}
	_, err := s.db.Collection(globalFeaturesCollection).UpdateOne(ctx,
		bson.M{"_id": globalFeaturesDocID},
		bson.M{
			op:     bson.M{"disabled": featureID},
			"$set": bson.M{"updated_at": time.Now().UTC(), "updated_by": actorID},
		},
		options.Update().SetUpsert(true),
	)
	return err
}
