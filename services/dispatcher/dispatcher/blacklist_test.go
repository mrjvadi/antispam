package dispatcher

import (
	"context"
	"testing"
)

// blacklist_test.go covers isBlacklisted's nil-safety only — neither
// *redisstore.Store nor *pgstore.Store can be faked from this package
// (both require live connections, matching dryrun_test.go's own
// documented testing boundary for this project). The live cache-aside
// read/write path and routeMessage's own ban+delete enforcement on a
// positive result are reused, nearly verbatim, from events-manager's own
// already-tested isBlacklisted/handleJoin pattern (manager.go) — this
// file only pins the one thing genuinely new here: a Dispatcher with no
// redis and no pg configured must never panic or error, it must just
// report "not blacklisted" and let the message through.
func TestIsBlacklisted_NoRedisNoPg_SafeDefault(t *testing.T) {
	d := noopLogDispatcher() // redis == nil, pg == nil
	banned, err := d.isBlacklisted(context.Background(), 12345)
	if err != nil {
		t.Fatalf("isBlacklisted with nil redis/pg returned an error: %v", err)
	}
	if banned {
		t.Fatalf("isBlacklisted with nil redis/pg reported banned=true, want false (fail-open, matching every other live-lookup-unavailable case in this codebase)")
	}
}
