package integration_test

import (
	"context"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
)

func mongostoreForIntegration(t *testing.T) *mongostore.Store {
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
	dbName := "antispam_integration_test"
	// Ping alone can succeed (often unauthenticated) against a Mongo that
	// still rejects writes — e.g. an unrelated pre-existing authenticated
	// instance already bound to this port in the sandbox, distinct from
	// this repo's own docker-compose mongo. A real write is the only
	// reliable "can this test actually use this instance" probe.
	probeErr := client.Database(dbName).Collection("_integration_probe").FindOne(ctx, map[string]any{}).Err()
	if probeErr != nil && probeErr != mongo.ErrNoDocuments {
		_ = client.Disconnect(ctx)
		t.Skipf("Mongo present but not usable (auth or other restriction) — skipping: %v", probeErr)
	}
	t.Cleanup(func() {
		_ = client.Database(dbName).Drop(context.Background())
		_ = client.Disconnect(context.Background())
	})
	store, err := mongostore.New(context.Background(), uri, dbName)
	if err != nil {
		t.Fatalf("mongostore.New: %v", err)
	}
	return store
}

// TestGroupsForAdminFindsOnlyGroupsWithSettingsPermission exercises the
// private-chat /panel flow's entry point end to end against real Mongo:
// shared/mongostore.GetAdminGroups (the reverse group_admins query, new
// this feature) feeding shared/groupsettings.GroupsForAdmin (the
// PermConfig filter on top of it). A DM'd admin should see every group
// where they hold PermConfig, and none where they don't or where their
// admin record has expired.
func TestGroupsForAdminFindsOnlyGroupsWithSettingsPermission(t *testing.T) {
	mongo := mongostoreForIntegration(t)
	settings := groupsettings.New(mongo, nil, time.Minute, logger.Nop())
	ctx := t.Context()

	userID := time.Now().UnixNano()
	groupWithConfig := userID + 1
	groupWithoutConfig := userID + 2
	groupExpired := userID + 3
	past := time.Now().Add(-time.Hour)

	for _, tt := range []struct {
		groupID int64
		entry   mongostore.GroupAdminEntry
	}{
		{groupWithConfig, mongostore.GroupAdminEntry{UserID: userID, Permissions: groupsettings.PermConfig}},
		{groupWithoutConfig, mongostore.GroupAdminEntry{UserID: userID, Permissions: groupsettings.PermBan}},
		{groupExpired, mongostore.GroupAdminEntry{UserID: userID, Permissions: groupsettings.PermConfig, ExpiresAt: &past}},
	} {
		if err := mongo.UpsertGroupAdmin(ctx, tt.groupID, tt.entry); err != nil {
			t.Fatalf("UpsertGroupAdmin: %v", err)
		}
	}

	groups, err := settings.GroupsForAdmin(ctx, userID)
	if err != nil {
		t.Fatalf("GroupsForAdmin: %v", err)
	}

	if len(groups) != 1 || groups[0] != groupWithConfig {
		t.Fatalf("GroupsForAdmin(%d) = %v, want exactly [%d]", userID, groups, groupWithConfig)
	}

	// A user registered nowhere must get an empty, non-nil-error result —
	// this is the "no groups" branch handlePanelCommandPV shows a
	// dedicated message for, not an error path.
	strangerGroups, err := settings.GroupsForAdmin(ctx, userID+999)
	if err != nil {
		t.Fatalf("GroupsForAdmin(stranger): %v", err)
	}
	if len(strangerGroups) != 0 {
		t.Fatalf("stranger unexpectedly administers groups: %v", strangerGroups)
	}
}
