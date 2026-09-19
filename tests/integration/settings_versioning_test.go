package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"github.com/mrjvadi/antispamV2/shared/mongostore"
)

const mongoTestURI = "mongodb://localhost:27018"

// mongoTestStore's availability check used to only check mongostore.New's
// error — the official Mongo driver connects lazily, so New almost never
// errors even when nothing is listening; the real failure only surfaces on
// the first live query, deep inside whatever test called this helper,
// after the driver's full server-selection timeout (found the hard way: a
// 60s hang instead of a clean skip once Mongo went down and something
// finally invalidated this package's stale test cache). Ping with a short,
// bounded timeout up front instead — the same skip-on-unavailable pattern
// every other store in this test suite already uses correctly (see
// action_executions_test.go's pg.Ping, aggregation_test.go's redis Ping).
func mongoTestStore(t *testing.T) *mongostore.Store {
	t.Helper()
	store, err := mongostore.New(context.Background(), mongoTestURI, "antispam")
	if err != nil {
		t.Skipf("Mongo not available: %v", err)
	}
	pingCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := store.Ping(pingCtx); err != nil {
		t.Skipf("Mongo not reachable: %v", err)
	}
	return store
}

// mongoRawCleanup opens a direct driver connection for test-row deletes —
// mongostore.Store deliberately doesn't expose its *mongo.Database (every
// write goes through named methods), same reasoning as pgstore's own
// no-DB()-accessor precedent (see fk_safety_test.go's rawPG).
func mongoRawCleanup(t *testing.T, collection string, filter bson.M) {
	t.Helper()
	client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(mongoTestURI))
	if err != nil {
		return
	}
	t.Cleanup(func() {
		_, _ = client.Database("antispam").Collection(collection).DeleteOne(context.Background(), filter)
		_ = client.Disconnect(context.Background())
	})
}

// TestSaveGroupSettingsVersionConflict is the regression test for plan 008
// §6.1's optimistic-concurrency requirement: a write against a stale
// version must fail with ErrVersionConflict instead of silently
// overwriting a concurrent writer's change (the previous behavior — a
// bare ReplaceOne with no version check at all).
func TestSaveGroupSettingsVersionConflict(t *testing.T) {
	store := mongoTestStore(t)
	ctx := context.Background()
	groupID := int64(-100900000099)
	mongoRawCleanup(t, "group_settings", bson.M{"_id": groupID})

	// First write: must not exist yet (expectedVersion=0) — succeeds and
	// stores version 1 (mirrors groupsettings.Store.UpdateSettings' own
	// "read version N, write version N+1" convention).
	require.NoError(t, store.SaveGroupSettings(ctx, mongostore.GroupSettingsDoc{GroupID: groupID, WarnLimit: 3, Version: 1}, 0))

	// A second "must not exist yet" write against the same id is a
	// conflict (the whole point of expectedVersion=0 meaning "brand new").
	err := store.SaveGroupSettings(ctx, mongostore.GroupSettingsDoc{GroupID: groupID, WarnLimit: 5, Version: 1}, 0)
	require.True(t, errors.Is(err, mongostore.ErrVersionConflict), "expected ErrVersionConflict, got %v", err)

	// Correct version (the stored doc is at version 1) succeeds and
	// advances the document to version 2.
	require.NoError(t, store.SaveGroupSettings(ctx, mongostore.GroupSettingsDoc{GroupID: groupID, WarnLimit: 7, Version: 2}, 1))

	// Stale version (1 again, simulating a second admin who read before
	// the write above) is now a conflict — the doc is at version 2.
	err = store.SaveGroupSettings(ctx, mongostore.GroupSettingsDoc{GroupID: groupID, WarnLimit: 9, Version: 2}, 1)
	require.True(t, errors.Is(err, mongostore.ErrVersionConflict), "expected stale-version write to conflict, got %v", err)

	doc, found, err := store.GetGroupSettings(ctx, groupID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, 7, doc.WarnLimit, "the stale write must not have applied")
}
