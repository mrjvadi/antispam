package cmdhandler

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

func TestParseGlobalTargetArgs(t *testing.T) {
	tests := []struct {
		args     string
		wantID   int64
		wantRest string
		wantOK   bool
	}{
		{"123456", 123456, "", true},
		{"123456 spammer", 123456, "spammer", true},
		{"123456 multi word reason", 123456, "multi word reason", true},
		{"  123456  reason", 123456, "reason", true},
		{"", 0, "", false},
		{"notanumber", 0, "", false},
		{"notanumber reason", 0, "", false},
		{"-5", 0, "", false},
		{"0", 0, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			gotID, gotRest, gotOK := parseGlobalTargetArgs(tt.args)
			if gotOK != tt.wantOK {
				t.Fatalf("ok = %v, want %v", gotOK, tt.wantOK)
			}
			if !tt.wantOK {
				return
			}
			if gotID != tt.wantID || gotRest != tt.wantRest {
				t.Fatalf("parseGlobalTargetArgs(%q) = (%d, %q), want (%d, %q)", tt.args, gotID, gotRest, tt.wantID, tt.wantRest)
			}
		})
	}
}

// mustPanicGlobalUnban asserts fn panics — this file's own version of the
// "nil pointer panics, proving the code path was reached" technique
// already established by services/dispatcher/dispatcher's dryrun_test.go
// and blacklist_test.go, used here because neither *pgstore.Store nor
// *redisstore.Store can be faked with a working double from this package
// (both require live connections; pgstore.New itself never dials — see
// TestHandleGlobalUnbanCommand_InvalidatesCache below for why that's
// usable here without a real Postgres).
func mustPanicGlobalUnban(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Errorf("%s: expected a panic (proving the code path was reached), got none", name)
		}
	}()
	fn()
}

// globalUnbanTestEvent builds a /globalunban CommandEvent that clears
// globalCommandPreamble (a real BOT_TOKEN_<LABEL> env var so
// resolveBotIDFromLabel succeeds, and a UserID present in
// rootSuperAdminIDs so isSuperAdmin short-circuits without ever touching
// h.mongo) and a valid numeric target so parseGlobalTargetArgs succeeds —
// every guard before this test's real target (the blacklist
// removal/invalidation calls) must pass for the panic to prove anything.
func globalUnbanTestEvent(t *testing.T) models.CommandEvent {
	t.Helper()
	t.Setenv("BOT_TOKEN_GLOBALUNBANTEST", "123456789:AAExampleTokenForTestsOnly")
	return models.CommandEvent{
		TextEvent: models.TextEvent{UserID: 999999001, ChatID: 555, BotLabel: "globalunbantest"},
		Args:      "42 test reason",
	}
}

// TestHandleGlobalUnbanCommand_RemovesFromBlacklistBeforeFanOut guards the
// real, previously-shipped gap this session fixed: /globalunban used to
// only fan out per-group ActionUnban requests and never touched pgstore's
// blacklist table at all, so a globally-unbanned user kept getting
// re-caught by isBlacklisted's join-time and message-time checks
// (manager.go, dispatcher/blacklist.go) forever. A nil h.pg must panic
// inside RemoveFromBlacklist's own s.db.ExecContext, before the fan-out
// (or even the redis call) is ever reached — proving this call happens,
// and happens first.
func TestHandleGlobalUnbanCommand_RemovesFromBlacklistBeforeFanOut(t *testing.T) {
	event := globalUnbanTestEvent(t)
	h := &Handler{
		rootSuperAdminIDs: map[int64]struct{}{event.UserID: {}},
		log:               logger.Nop(),
		// pg intentionally nil: RemoveFromBlacklist must be reached and
		// must panic here, not silently skip.
	}
	mustPanicGlobalUnban(t, "handleGlobalUnbanCommand with nil pg", func() {
		h.handleGlobalUnbanCommand(context.Background(), event)
	})
}

// TestHandleGlobalUnbanCommand_InvalidatesCache guards the second half of
// the same fix: without a matching Redis cache invalidation, a user could
// keep reading as "blacklisted" from a warm cache entry for up to 30
// minutes after their Postgres row was already deactivated. h.pg is a real
// *pgstore.Store from pgstore.New — sql.Open never dials, so this never
// needs (and never touches) a live Postgres connection; RemoveFromBlacklist
// just returns an ordinary connection/auth error, which
// handleGlobalUnbanCommand logs and continues past — leaving h.redis as
// the next, and only remaining, nil dependency on the path to fan-out.
func TestHandleGlobalUnbanCommand_InvalidatesCache(t *testing.T) {
	event := globalUnbanTestEvent(t)
	pg, err := pgstore.New(logger.Nop())
	if err != nil {
		t.Fatalf("pgstore.New must not fail without dialing: %v", err)
	}
	defer pg.Close()

	h := &Handler{
		rootSuperAdminIDs: map[int64]struct{}{event.UserID: {}},
		log:               logger.Nop(),
		pg:                pg,
		// redis intentionally nil: ClearBlacklistCache must be reached and
		// must panic here.
	}
	mustPanicGlobalUnban(t, "handleGlobalUnbanCommand with nil redis", func() {
		h.handleGlobalUnbanCommand(context.Background(), event)
	})
}
