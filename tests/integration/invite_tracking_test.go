package integration_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// TestInviteTracking exercises RecordInviteJoin/GetInviteJoinCount/
// FlagInviteLink (prog.md §34) against a real Postgres instance — pgstore
// wraps *sql.DB directly with no fake/mock layer anywhere in this codebase,
// so this is an integration test, not a unit test, matching prog.md §68's
// own split between the two.
func TestInviteTracking(t *testing.T) {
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
	groupID := int64(-100900000001)
	link := fmt.Sprintf("https://t.me/+test-invite-%d", time.Now().UnixNano())
	creatorID := int64(555000111)

	// The referenced group must exist first (invite_links.group_id has an
	// FK on groups(id)), same requirement RecordInviteJoin's real callers
	// (events-manager) already satisfy via UpsertGroup before this runs.
	require.NoError(t, pg.UpsertGroup(ctx, groupID, "", ""))

	// A link nobody has joined through yet.
	count, found, err := pg.GetInviteJoinCount(ctx, link)
	require.NoError(t, err)
	require.False(t, found, "brand-new link should not be found")
	require.Equal(t, int64(0), count)

	// First join creates the row with join_count = 1.
	require.NoError(t, pg.RecordInviteJoin(ctx, link, groupID, creatorID))
	count, found, err = pg.GetInviteJoinCount(ctx, link)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, int64(1), count)

	// A second join increments the same row rather than creating another.
	require.NoError(t, pg.RecordInviteJoin(ctx, link, groupID, creatorID))
	count, _, err = pg.GetInviteJoinCount(ctx, link)
	require.NoError(t, err)
	require.Equal(t, int64(2), count)

	// Flagging is independent of the join count.
	require.NoError(t, pg.FlagInviteLink(ctx, link))
}
