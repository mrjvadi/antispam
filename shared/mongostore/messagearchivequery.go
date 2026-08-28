package mongostore

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// maxArchivedMessagesQueryLimit is the hard ceiling on how many
// message_archive documents ListArchivedMessages will ever return in one
// call, regardless of what the caller asks for — a "what if lock X had
// been on" replay query (msganalyzer/replay) runs on demand from an admin
// surface, not a hot path, but a group with a very active window must
// still never be able to pull an unbounded scan into memory.
const maxArchivedMessagesQueryLimit = 5000

// ArchivedMessageQuery is one bounded window lookup against
// message_archive: every message archived for groupID whose CreatedAt
// falls in [Since, Until].
//
// IMPORTANT caveat this query cannot fix (see ArchiveMessage's own doc
// comment, and mongostore's package doc comment: "an evidence archive for
// flagged content — never clean messages"): a message that violated
// nothing under the settings active at the time it arrived was never
// archived at all, so it is invisible to this query no matter how wide
// Since/Until are. Any count built from this query's results is therefore
// a LOWER BOUND on "how many messages actually matched some condition in
// this window" — never an exact total — because it only ever sees the
// subset of messages that happened to already trip at least one rule
// under whatever settings were active when they arrived.
type ArchivedMessageQuery struct {
	GroupID int64
	Since   time.Time
	Until   time.Time
	// Limit caps how many documents are returned; <=0 or > the package's
	// hard ceiling is clamped to that ceiling.
	Limit int
}

// ArchivedMessagesPage is ListArchivedMessages' result — Truncated is true
// when strictly more matching documents exist than Limit allowed through,
// so a caller computing a count/rate from Messages can tell whether it
// saw the whole window or only a prefix of it.
type ArchivedMessagesPage struct {
	Messages  []MessageArchiveDoc
	Truncated bool
}

// ListArchivedMessages returns archived messages for one group in one
// time window, oldest first, bounded by Limit (see
// maxArchivedMessagesQueryLimit) — the read side of ArchiveMessage/the
// message_archive collection, added for the command-engine Phase 5
// "replay" query (msganalyzer/replay): re-running a Rule Engine lock's
// real matcher against a bounded slice of already-archived message text
// to estimate how many of those specific messages it would also have
// flagged. See ArchivedMessageQuery's own doc comment for why this can
// only ever produce a lower bound, never an exact count.
func (s *Store) ListArchivedMessages(ctx context.Context, q ArchivedMessageQuery) (ArchivedMessagesPage, error) {
	limit := q.Limit
	if limit <= 0 || limit > maxArchivedMessagesQueryLimit {
		limit = maxArchivedMessagesQueryLimit
	}

	filter := bson.M{
		"group_id":   q.GroupID,
		"created_at": bson.M{"$gte": q.Since, "$lte": q.Until},
	}
	// Fetch one extra document past limit purely to detect truncation
	// without a separate CountDocuments round-trip.
	opts := options.Find().
		SetSort(bson.D{{Key: "created_at", Value: 1}}).
		SetLimit(int64(limit) + 1)

	cur, err := s.db.Collection(messageArchiveCollection).Find(ctx, filter, opts)
	if err != nil {
		return ArchivedMessagesPage{}, err
	}
	defer cur.Close(ctx)

	var docs []MessageArchiveDoc
	if err := cur.All(ctx, &docs); err != nil {
		return ArchivedMessagesPage{}, err
	}

	truncated := len(docs) > limit
	if truncated {
		docs = docs[:limit]
	}
	return ArchivedMessagesPage{Messages: docs, Truncated: truncated}, nil
}
