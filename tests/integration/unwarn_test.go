package integration_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// TestRemoveLatestWarn is the regression test for plan 008 §5.1's /unwarn
// fix: the command was registered but had no handler at all before this
// pass. RemoveLatestWarn is /unwarn's actual data-layer behavior — remove
// the single most recent warn (Rose's own "undo the last warning"
// semantics) and report the new rolling count.
func TestRemoveLatestWarn(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	if err := pg.Ping(context.Background()); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}

	ctx := context.Background()
	groupID := int64(-100900000043)
	userID := int64(937281645)
	t.Cleanup(func() {
		db := rawPG(t)
		_, _ = db.ExecContext(ctx, `DELETE FROM warns WHERE group_id = $1 AND user_id = $2`, groupID, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM groups WHERE id = $1`, groupID)
	})

	// Nothing to remove yet — not an error, just removed=false.
	count, removed, err := pg.RemoveLatestWarn(ctx, groupID, userID)
	require.NoError(t, err)
	require.False(t, removed)
	require.Equal(t, int64(0), count)

	// Two warns, then remove one — count drops from 2 to 1.
	_, err = pg.AddWarn(ctx, groupID, userID, 0, "first warn")
	require.NoError(t, err)
	warnCount, err := pg.AddWarn(ctx, groupID, userID, 0, "second warn")
	require.NoError(t, err)
	require.Equal(t, int64(2), warnCount)

	newCount, removed, err := pg.RemoveLatestWarn(ctx, groupID, userID)
	require.NoError(t, err)
	require.True(t, removed)
	require.Equal(t, int64(1), newCount)

	finalCount, err := pg.GetWarnCount(ctx, groupID, userID)
	require.NoError(t, err)
	require.Equal(t, int64(1), finalCount)
}
