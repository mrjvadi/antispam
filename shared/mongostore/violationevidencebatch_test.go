package mongostore

import (
	"context"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// violationevidencebatch_test.go covers Lever 2 batching's Bucket C item 1:
// SaveViolationEvidenceBatch, the cross-message batching counterpart to
// SaveViolationEvidence used by the NATS batch consumer (services/
// message-analyzer/msganalyzer/violationevidencebatch.go). Same real-Mongo,
// skip-if-unreachable convention as messagearchivequery_test.go right above
// this file in the same package (realStoreForQueryTest), reused as-is.
//
// These tests prove the property the batch consumer actually depends on:
// all-succeed lands every document in one InsertMany call, and — the whole
// point of the SetOrdered(false) design — one bad document's rejection does
// not stop every other document in the same call from landing.

// TestSaveViolationEvidenceBatch_AllSucceedLandEveryDoc proves the common
// case: N independent violation-evidence documents, all valid, land as one
// InsertMany call and every one is reported succeeded.
func TestSaveViolationEvidenceBatch_AllSucceedLandEveryDoc(t *testing.T) {
	store := realStoreForQueryTest(t)
	ctx := context.Background()

	groupID := int64(778901)
	confidence := 0.9
	docs := make([]ViolationEvidenceDoc, 0, 5)
	for i := 0; i < 5; i++ {
		docs = append(docs, ViolationEvidenceDoc{
			GroupID:       groupID,
			UserID:        int64(i + 1),
			ViolationType: "link_spam",
			Severity:      2,
			Detail:        "test evidence",
			Confidence:    &confidence,
			SourceService: "message-analyzer",
			RefMessageID:  int64(i + 100),
		})
	}

	succeeded, err := store.SaveViolationEvidenceBatch(ctx, docs)
	if err != nil {
		t.Fatalf("SaveViolationEvidenceBatch: %v", err)
	}
	if len(succeeded) != len(docs) {
		t.Fatalf("got %d results, want %d", len(succeeded), len(docs))
	}
	for i, ok := range succeeded {
		if !ok {
			t.Errorf("doc %d expected to succeed", i)
		}
	}

	count, err := store.db.Collection(violationEvidenceCollection).CountDocuments(ctx, bson.M{"group_id": groupID})
	if err != nil {
		t.Fatalf("CountDocuments: %v", err)
	}
	if int(count) != len(docs) {
		t.Errorf("landed %d documents, want %d", count, len(docs))
	}
}

// TestSaveViolationEvidenceBatch_OneBadDocDoesNotKillTheRest manufactures a
// genuine per-document write rejection (not a synthetic one) via a
// test-only unique index on ref_message_id — violation_evidence itself
// carries no unique index in production (see this method's own doc
// comment: "today's schema has no unique index"), so this index exists
// only inside this test's own throwaway database, purely to exercise the
// real InsertMany/SetOrdered(false)/BulkWriteException mechanism the
// method depends on, exactly like upsertgroupmemberbatchmulti_test.go
// manufactures a real lock-timeout rather than mocking one.
func TestSaveViolationEvidenceBatch_OneBadDocDoesNotKillTheRest(t *testing.T) {
	store := realStoreForQueryTest(t)
	ctx := context.Background()
	coll := store.db.Collection(violationEvidenceCollection)

	indexName, err := coll.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "ref_message_id", Value: 1}},
		Options: options.Index().SetUnique(true).SetName("test_unique_ref_message_id"),
	})
	if err != nil {
		t.Fatalf("create test unique index: %v", err)
	}
	t.Cleanup(func() { _, _ = coll.Indexes().DropOne(context.Background(), indexName) })

	const dupRefMessageID = int64(555001)
	if _, err := coll.InsertOne(ctx, bson.M{
		"group_id":       int64(1),
		"user_id":        int64(1),
		"violation_type": "pre_existing",
		"ref_message_id": dupRefMessageID,
		"created_at":     time.Now().UTC(),
	}); err != nil {
		t.Fatalf("seed pre-existing doc: %v", err)
	}

	docs := []ViolationEvidenceDoc{
		{GroupID: 2, UserID: 2, ViolationType: "good_one", RefMessageID: 700001, SourceService: "message-analyzer"},
		{GroupID: 3, UserID: 3, ViolationType: "bad_one", RefMessageID: dupRefMessageID, SourceService: "message-analyzer"}, // collides with the pre-existing doc
		{GroupID: 4, UserID: 4, ViolationType: "good_two", RefMessageID: 700002, SourceService: "message-analyzer"},
	}

	succeeded, err := store.SaveViolationEvidenceBatch(ctx, docs)
	if err != nil {
		t.Fatalf("the whole-batch call itself must succeed even though one document inside it fails: %v", err)
	}
	if len(succeeded) != 3 {
		t.Fatalf("got %d results, want 3", len(succeeded))
	}
	if !succeeded[0] {
		t.Error("doc 0 (good_one) expected to succeed")
	}
	if succeeded[1] {
		t.Error("doc 1 (bad_one, duplicate ref_message_id) expected to fail")
	}
	if !succeeded[2] {
		t.Error("doc 2 (good_two) expected to succeed — must not be sunk by doc 1's failure")
	}

	for _, want := range []string{"good_one", "good_two"} {
		count, err := coll.CountDocuments(ctx, bson.M{"violation_type": want})
		if err != nil {
			t.Fatalf("CountDocuments(%q): %v", want, err)
		}
		if count != 1 {
			t.Errorf("violation_type=%q landed %d times, want 1", want, count)
		}
	}
	count, err := coll.CountDocuments(ctx, bson.M{"violation_type": "bad_one"})
	if err != nil {
		t.Fatalf("CountDocuments(bad_one): %v", err)
	}
	if count != 0 {
		t.Errorf("violation_type=\"bad_one\" landed %d times, want 0 (rejected by the unique index)", count)
	}
}

// TestSaveViolationEvidenceBatch_EmptyInputIsNoop guards the len==0 early
// return — mirrors TestUpsertGroupMemberBatchMulti_EmptyInputIsNoop's own
// reasoning: a nil/empty slice must stay cheap and safe rather than
// attempting an InsertMany with zero documents (which the driver itself
// rejects with ErrEmptySlice).
func TestSaveViolationEvidenceBatch_EmptyInputIsNoop(t *testing.T) {
	store := realStoreForQueryTest(t)

	succeeded, err := store.SaveViolationEvidenceBatch(context.Background(), nil)
	if err != nil {
		t.Fatalf("SaveViolationEvidenceBatch(nil): %v", err)
	}
	if succeeded != nil {
		t.Errorf("succeeded = %v, want nil", succeeded)
	}
}
