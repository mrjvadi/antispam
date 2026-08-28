package mongostore

import (
	"context"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// realStoreForQueryTest connects to a real local Mongo (docker-compose's
// mongo service) and skips the test outright when one isn't reachable —
// same convention as tests/integration/panel_pv_test.go's
// mongostoreForIntegration, kept in-package here since this test only
// needs Store's own exported method, not any other package's fixtures.
func realStoreForQueryTest(t *testing.T) *Store {
	t.Helper()
	uri := "mongodb://localhost:27017"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		t.Skipf("Mongo not available — run: docker compose up mongo: %v", err)
	}
	if err := client.Ping(ctx, nil); err != nil {
		_ = client.Disconnect(ctx)
		t.Skipf("Mongo not available — run: docker compose up mongo: %v", err)
	}

	dbName := "antispam_mongostore_query_test"
	probeErr := client.Database(dbName).Collection("_probe").FindOne(ctx, map[string]any{}).Err()
	if probeErr != nil && probeErr != mongo.ErrNoDocuments {
		_ = client.Disconnect(ctx)
		t.Skipf("Mongo present but not usable (auth or other restriction): %v", probeErr)
	}

	t.Cleanup(func() {
		_ = client.Database(dbName).Drop(context.Background())
		_ = client.Disconnect(context.Background())
	})

	store, err := New(context.Background(), uri, dbName)
	if err != nil {
		t.Fatalf("mongostore.New: %v", err)
	}
	return store
}

func TestListArchivedMessages_FiltersByGroupAndWindow(t *testing.T) {
	store := realStoreForQueryTest(t)
	ctx := context.Background()

	groupID := int64(778899)
	otherGroupID := int64(778900)
	now := time.Now().UTC()

	msgs := []MessageArchiveDoc{
		{GroupID: groupID, UserID: 1, MessageID: 1, Text: "in window", CreatedAt: now.Add(-10 * 24 * time.Hour)},
		{GroupID: groupID, UserID: 2, MessageID: 2, Text: "also in window", CreatedAt: now.Add(-5 * 24 * time.Hour)},
		{GroupID: groupID, UserID: 3, MessageID: 3, Text: "too old", CreatedAt: now.Add(-90 * 24 * time.Hour)},
		{GroupID: otherGroupID, UserID: 4, MessageID: 4, Text: "different group", CreatedAt: now.Add(-5 * 24 * time.Hour)},
	}
	for _, m := range msgs {
		if err := store.ArchiveMessage(ctx, m); err != nil {
			t.Fatalf("ArchiveMessage: %v", err)
		}
	}

	page, err := store.ListArchivedMessages(ctx, ArchivedMessageQuery{
		GroupID: groupID,
		Since:   now.Add(-30 * 24 * time.Hour),
		Until:   now,
	})
	if err != nil {
		t.Fatalf("ListArchivedMessages: %v", err)
	}
	if page.Truncated {
		t.Error("page.Truncated = true, want false (well under the limit)")
	}
	if len(page.Messages) != 2 {
		t.Fatalf("got %d messages, want 2 (only groupID's messages inside the window)", len(page.Messages))
	}
	for _, m := range page.Messages {
		if m.GroupID != groupID {
			t.Errorf("got message from group %d, want only %d", m.GroupID, groupID)
		}
	}
	// Oldest first.
	if page.Messages[0].MessageID != 1 || page.Messages[1].MessageID != 2 {
		t.Errorf("messages not oldest-first: got MessageIDs %d, %d", page.Messages[0].MessageID, page.Messages[1].MessageID)
	}
}

func TestListArchivedMessages_TruncatesAtLimit(t *testing.T) {
	store := realStoreForQueryTest(t)
	ctx := context.Background()

	groupID := int64(998877)
	now := time.Now().UTC()
	for i := 0; i < 5; i++ {
		err := store.ArchiveMessage(ctx, MessageArchiveDoc{
			GroupID: groupID, UserID: int64(i), MessageID: int64(i),
			Text: "x", CreatedAt: now.Add(time.Duration(-i) * time.Minute),
		})
		if err != nil {
			t.Fatalf("ArchiveMessage: %v", err)
		}
	}

	page, err := store.ListArchivedMessages(ctx, ArchivedMessageQuery{
		GroupID: groupID,
		Since:   now.Add(-1 * time.Hour),
		Until:   now.Add(time.Minute),
		Limit:   3,
	})
	if err != nil {
		t.Fatalf("ListArchivedMessages: %v", err)
	}
	if len(page.Messages) != 3 {
		t.Fatalf("got %d messages, want 3 (Limit)", len(page.Messages))
	}
	if !page.Truncated {
		t.Error("page.Truncated = false, want true (5 messages exist, only 3 fit)")
	}
}

func TestListArchivedMessages_EmptyWindowReturnsNoMessages(t *testing.T) {
	store := realStoreForQueryTest(t)
	ctx := context.Background()

	page, err := store.ListArchivedMessages(ctx, ArchivedMessageQuery{
		GroupID: 1,
		Since:   time.Now().Add(-time.Hour),
		Until:   time.Now(),
	})
	if err != nil {
		t.Fatalf("ListArchivedMessages: %v", err)
	}
	if len(page.Messages) != 0 || page.Truncated {
		t.Errorf("got %+v, want an empty, non-truncated page", page)
	}
}
