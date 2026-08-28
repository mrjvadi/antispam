package mongostore

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"github.com/mrjvadi/antispamV2/shared/models"
)

const (
	messageArchiveCollection    = "message_archive"
	violationEvidenceCollection = "violation_evidence"
)

// MessageArchiveDoc is the full content of a message that tripped at least
// one violation. Clean messages are never archived.
type MessageArchiveDoc struct {
	GroupID        int64                  `bson:"group_id"`
	UserID         int64                  `bson:"user_id"`
	MessageID      int64                  `bson:"message_id"`
	BotLabel       string                 `bson:"bot_label,omitempty"`
	Text           string                 `bson:"text,omitempty"`
	NormalizedHash string                 `bson:"normalized_hash,omitempty"`
	Entities       []models.MessageEntity `bson:"entities,omitempty"`
	MediaType      string                 `bson:"media_type,omitempty"`
	CreatedAt      time.Time              `bson:"created_at"`
}

func (s *Store) ArchiveMessage(ctx context.Context, doc MessageArchiveDoc) error {
	if doc.CreatedAt.IsZero() {
		doc.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.Collection(messageArchiveCollection).InsertOne(ctx, doc)
	return err
}

// GetArchivedMessageText returns the raw text ArchiveMessage stored for one
// (group, message) pair — the read half of "capture the flagged text" that
// backs command-handler's profanity-notice reveal button (see
// cmdhandler.handleRevealCallback): a message deleted for matching
// ProfanityRule is archived here exactly like any other violation (see
// message-analyzer's archiveViolations), and this is the first caller that
// ever reads it back. found is false, with a nil error, when nothing was
// archived for this message (e.g. Mongo was unavailable at delete time, or
// the flagged message carried no text at all) — the caller's own job to
// turn that into a user-facing "not available" toast, not this method's.
//
// Sorted newest-first defensively: ArchiveMessage is only ever called once
// per (group, message) in today's callers, but this guards against a
// future double-write silently returning an arbitrary row instead of the
// latest one.
func (s *Store) GetArchivedMessageText(ctx context.Context, groupID, messageID int64) (text string, found bool, err error) {
	var doc MessageArchiveDoc
	opts := options.FindOne().SetSort(bson.D{{Key: "created_at", Value: -1}})
	err = s.db.Collection(messageArchiveCollection).FindOne(ctx,
		bson.M{"group_id": groupID, "message_id": messageID}, opts).Decode(&doc)
	if err == mongo.ErrNoDocuments {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return doc.Text, true, nil
}

// ViolationEvidenceDoc records why something was flagged — one document per
// violation, produced by message-analyzer (text-based checks) and
// nsfw-scanner (media/profile checks).
type ViolationEvidenceDoc struct {
	GroupID       int64    `bson:"group_id"`
	UserID        int64    `bson:"user_id"`
	ViolationType string   `bson:"violation_type"`
	Severity      int      `bson:"severity,omitempty"`
	Detail        string   `bson:"detail,omitempty"`
	Confidence    *float64 `bson:"confidence,omitempty"` // set for NSFW/profile checks
	SourceService string   `bson:"source_service"`
	RefMessageID  int64    `bson:"ref_message_id,omitempty"`
	// NormalizerVersion (plan 009 Phase B) records which shadow-normalizer
	// version was active when this evidence was produced, so a later
	// fingerprint-pipeline change can be correlated against evidence
	// collected under the old one. Empty for evidence sources (e.g.
	// nsfw-scanner) that don't run the text normalizer at all.
	NormalizerVersion string    `bson:"normalizer_version,omitempty"`
	CreatedAt         time.Time `bson:"created_at"`
}

func (s *Store) SaveViolationEvidence(ctx context.Context, doc ViolationEvidenceDoc) error {
	if doc.CreatedAt.IsZero() {
		doc.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.Collection(violationEvidenceCollection).InsertOne(ctx, bson.M{
		"group_id":           doc.GroupID,
		"user_id":            doc.UserID,
		"violation_type":     doc.ViolationType,
		"severity":           doc.Severity,
		"detail":             doc.Detail,
		"confidence":         doc.Confidence,
		"source_service":     doc.SourceService,
		"ref_message_id":     doc.RefMessageID,
		"normalizer_version": doc.NormalizerVersion,
		"created_at":         doc.CreatedAt,
	})
	return err
}
