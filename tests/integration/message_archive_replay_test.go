package integration_test

import (
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer/replay"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
)

// TestReplaySimulate_EndToEndAgainstRealMongo exercises command-engine
// Phase 5's replay query the way a future learning-worker recommendation
// would: archive a few real messages the way message-analyzer's own
// archiveViolations does, then ask "if the cyrillic lock had been on for
// this window, how many of the messages already on file would it also
// have flagged" — proving the full path (mongostoreForIntegration's real
// Mongo -> mongostore.ListArchivedMessages -> replay.Simulate ->
// msganalyzer.Normalize + the real rules.CyrillicRule.Evaluate) works
// end to end, not just each half in isolation.
func TestReplaySimulate_EndToEndAgainstRealMongo(t *testing.T) {
	mongo := mongostoreForIntegration(t)
	ctx := t.Context()

	groupID := time.Now().UnixNano()
	now := time.Now().UTC()

	docs := []mongostore.MessageArchiveDoc{
		{GroupID: groupID, UserID: 1, MessageID: 1, Text: "привет всем это спам", CreatedAt: now.Add(-2 * 24 * time.Hour)},
		{GroupID: groupID, UserID: 2, MessageID: 2, Text: "totally normal english message", CreatedAt: now.Add(-1 * 24 * time.Hour)},
	}
	for _, d := range docs {
		if err := mongo.ArchiveMessage(ctx, d); err != nil {
			t.Fatalf("ArchiveMessage: %v", err)
		}
	}

	res, err := replay.Simulate(ctx, mongo, replay.Request{
		LockID:   "cyrillic",
		GroupID:  groupID,
		Since:    now.Add(-30 * 24 * time.Hour),
		Until:    now,
		Settings: groupsettings.Settings{Language: "en"},
	})
	if err != nil {
		t.Fatalf("replay.Simulate: %v", err)
	}
	if res.MessagesExamined != 2 {
		t.Fatalf("MessagesExamined = %d, want 2", res.MessagesExamined)
	}
	if res.MatchCount != 1 {
		t.Fatalf("MatchCount = %d, want 1 (only the cyrillic message should match)", res.MatchCount)
	}
	if !res.NeverExact {
		t.Error("NeverExact must be true — this is a lower-bound estimate by construction")
	}
	if len(res.Notes) == 0 {
		t.Error("Notes must carry the lower-bound caveat")
	}
}

// TestReplaySimulate_UnsupportedLock_RejectsRatherThanGuessing pins the
// deliberate scope-down: a structural lock (no archived signal exists for
// it — see the replay package's own doc comment) must be refused, not
// answered with a misleadingly precise-looking zero.
func TestReplaySimulate_UnsupportedLock_RejectsRatherThanGuessing(t *testing.T) {
	mongo := mongostoreForIntegration(t)
	ctx := t.Context()

	_, err := replay.Simulate(ctx, mongo, replay.Request{
		LockID:  "photo",
		GroupID: 1,
		Since:   time.Now().Add(-time.Hour),
		Until:   time.Now(),
	})
	if err == nil {
		t.Fatal("expected an error for an unsupported structural lock, got nil")
	}
}
