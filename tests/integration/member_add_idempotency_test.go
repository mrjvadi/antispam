package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// TestMemberAddIdempotency covers plan 001's redelivery-safety fix:
// RecordMemberAdd must not double-count when events-manager Naks and
// retries a chat-action event (handleJoin re-runs with the same
// event.UpdateID), while a genuine re-add (a different Telegram update)
// must still count.
func TestMemberAddIdempotency(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available — run: docker compose up postgres: %v", err)
	}
	if err := pg.Ping(context.Background()); err != nil {
		pg.Close()
		t.Skipf("Postgres not reachable: %v", err)
	}
	defer pg.Close()

	ctx := context.Background()
	now := time.Now().UnixNano()
	groupID := -(1009000000000 + now%1_000_000)
	adderID := now % 1_000_000_000
	addedUserID := adderID + 1
	updateID := now

	require.NoError(t, pg.UpsertGroup(ctx, groupID, "", ""))

	// Same updateID recorded twice (simulating a Nak-retry re-running
	// handleJoin) must not double-count.
	require.NoError(t, pg.RecordMemberAdd(ctx, groupID, adderID, addedUserID, updateID))
	require.NoError(t, pg.RecordMemberAdd(ctx, groupID, adderID, addedUserID, updateID))

	_, total, err := pg.GetMemberAddCounts(ctx, groupID, adderID)
	require.NoError(t, err)
	require.Equal(t, int64(1), total, "retrying the same update must not double-count")

	// A different updateID (a genuine second add) must still count.
	require.NoError(t, pg.RecordMemberAdd(ctx, groupID, adderID, addedUserID, updateID+1))

	_, total, err = pg.GetMemberAddCounts(ctx, groupID, adderID)
	require.NoError(t, err)
	require.Equal(t, int64(2), total, "a genuinely different update must still count")
}
