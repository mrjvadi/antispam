package cmdhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// TestAttemptJoinWithSelfHealDeps_BannedThenUnbanSucceeds covers the
// self-heal path /jointolink has always run inline: the first join fails,
// the link resolves to a known group, and the unban+retry succeeds — the
// caller must see joinOutcomeSucceededAfterUnban with the retried join's
// own result, never the original failure.
func TestAttemptJoinWithSelfHealDeps_BannedThenUnbanSucceeds(t *testing.T) {
	healedResult := joinInviteResult{GroupID: 555, Title: "Recovered Group"}
	deps := joinAttemptDeps{
		join: func(ctx context.Context, slot, link string) (joinInviteResult, error) {
			return joinInviteResult{}, errors.New("rpc error code 400: USER_BANNED_IN_CHANNEL")
		},
		lookupLinkGroup: func(ctx context.Context, link string) (int64, bool, error) {
			return 555, true, nil
		},
		unbanAndRejoin: func(ctx context.Context, groupID int64, slot, link string) (joinInviteResult, bool) {
			if groupID != 555 {
				t.Fatalf("unbanAndRejoin got groupID=%d, want 555", groupID)
			}
			return healedResult, true
		},
	}

	outcome := attemptJoinWithSelfHealDeps(context.Background(), "slot-a", "https://t.me/+abc", deps, logger.New("error"))
	if outcome.Kind != joinOutcomeSucceededAfterUnban {
		t.Fatalf("Kind = %v, want joinOutcomeSucceededAfterUnban", outcome.Kind)
	}
	if outcome.Result != healedResult {
		t.Fatalf("Result = %+v, want %+v", outcome.Result, healedResult)
	}
	if outcome.Err != nil {
		t.Fatalf("Err = %v, want nil on a healed outcome", outcome.Err)
	}
}

// TestAttemptJoinWithSelfHealDeps_NotBannedFallsThroughToFailure covers the
// case the self-heal step correctly declines to "fix": the account isn't
// banned there (unbanAndRejoin reports ok=false), so the ORIGINAL error is
// what should come back classified — this is what lets
// handleJoinToLinkCommand's own step 2 (a different account entirely) take
// over, and what /joinallbots needs to report a real, non-ban failure.
func TestAttemptJoinWithSelfHealDeps_NotBannedFallsThroughToFailure(t *testing.T) {
	originalErr := errors.New("rpc error code 400: INVITE_HASH_EXPIRED")
	deps := joinAttemptDeps{
		join: func(ctx context.Context, slot, link string) (joinInviteResult, error) {
			return joinInviteResult{}, originalErr
		},
		lookupLinkGroup: func(ctx context.Context, link string) (int64, bool, error) {
			return 555, true, nil
		},
		unbanAndRejoin: func(ctx context.Context, groupID int64, slot, link string) (joinInviteResult, bool) {
			return joinInviteResult{}, false // not banned there — this step correctly does nothing
		},
	}

	outcome := attemptJoinWithSelfHealDeps(context.Background(), "slot-a", "https://t.me/+abc", deps, logger.New("error"))
	if outcome.Kind != joinOutcomeFailed {
		t.Fatalf("Kind = %v, want joinOutcomeFailed", outcome.Kind)
	}
	if !errors.Is(outcome.Err, originalErr) {
		t.Fatalf("Err = %v, want the original join error preserved", outcome.Err)
	}
	if outcome.ReasonKey != "cmd.joinallbots_reason_link_expired" {
		t.Fatalf("ReasonKey = %q, want cmd.joinallbots_reason_link_expired", outcome.ReasonKey)
	}
}

// TestAttemptJoinWithSelfHealDeps_UnknownErrorClassifiedNoCrash covers an
// error this package has no specific classification for (and the "external
// link, no known group" path — lookupLinkGroup reports found=false, so the
// ban self-heal must be skipped entirely, not called with a zero groupID):
// the result must still be a clean joinOutcomeFailed with a non-empty
// classified reason, never a panic and never an empty ReasonKey.
func TestAttemptJoinWithSelfHealDeps_UnknownErrorClassifiedNoCrash(t *testing.T) {
	originalErr := errors.New("rpc error code 500: SOME_NEW_ERROR_TELEGRAM_INVENTED")
	unbanCalled := false
	deps := joinAttemptDeps{
		join: func(ctx context.Context, slot, link string) (joinInviteResult, error) {
			return joinInviteResult{}, originalErr
		},
		lookupLinkGroup: func(ctx context.Context, link string) (int64, bool, error) {
			return 0, false, nil // external link we never created/observed
		},
		unbanAndRejoin: func(ctx context.Context, groupID int64, slot, link string) (joinInviteResult, bool) {
			unbanCalled = true
			return joinInviteResult{}, false
		},
	}

	outcome := attemptJoinWithSelfHealDeps(context.Background(), "slot-a", "https://t.me/+xyz", deps, logger.New("error"))
	if unbanCalled {
		t.Fatalf("unbanAndRejoin must not be called when the link resolves to no known group")
	}
	if outcome.Kind != joinOutcomeFailed {
		t.Fatalf("Kind = %v, want joinOutcomeFailed", outcome.Kind)
	}
	if outcome.ReasonKey == "" {
		t.Fatal("ReasonKey must never be empty for a failed outcome")
	}
	if outcome.ReasonKey != "cmd.joinallbots_reason_unknown" {
		t.Fatalf("ReasonKey = %q, want cmd.joinallbots_reason_unknown", outcome.ReasonKey)
	}
	if !errors.Is(outcome.Err, originalErr) {
		t.Fatalf("Err = %v, want the original join error preserved", outcome.Err)
	}
}

// TestAttemptJoinWithSelfHealDeps_SucceedsOutright is the plain happy path
// with no self-heal involved at all — lookupLinkGroup/unbanAndRejoin must
// never even be consulted.
func TestAttemptJoinWithSelfHealDeps_SucceedsOutright(t *testing.T) {
	want := joinInviteResult{GroupID: 42, Title: "Some Group"}
	deps := joinAttemptDeps{
		join: func(ctx context.Context, slot, link string) (joinInviteResult, error) {
			return want, nil
		},
		lookupLinkGroup: func(ctx context.Context, link string) (int64, bool, error) {
			t.Fatal("lookupLinkGroup must not be called when the join already succeeded")
			return 0, false, nil
		},
		unbanAndRejoin: func(ctx context.Context, groupID int64, slot, link string) (joinInviteResult, bool) {
			t.Fatal("unbanAndRejoin must not be called when the join already succeeded")
			return joinInviteResult{}, false
		},
	}

	outcome := attemptJoinWithSelfHealDeps(context.Background(), "slot-a", "https://t.me/+abc", deps, logger.New("error"))
	if outcome.Kind != joinOutcomeSucceeded {
		t.Fatalf("Kind = %v, want joinOutcomeSucceeded", outcome.Kind)
	}
	if outcome.Result != want {
		t.Fatalf("Result = %+v, want %+v", outcome.Result, want)
	}
}

// TestJoinFailureReasonKey_Classifications is a direct table test of the
// pure string-classification function joinallbots' failure list renders
// through.
func TestJoinFailureReasonKey_Classifications(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil error", nil, ""},
		{"banned", errors.New("rpc error code 400: USER_BANNED_IN_CHANNEL"), "cmd.joinallbots_reason_banned"},
		{"expired invite", errors.New("rpc error code 400: INVITE_HASH_EXPIRED"), "cmd.joinallbots_reason_link_expired"},
		{"invalid invite", errors.New("rpc error code 400: INVITE_HASH_INVALID"), "cmd.joinallbots_reason_link_expired"},
		{"flood wait", errors.New("rpc error code 420: FLOOD_WAIT_60 (60)"), "cmd.joinallbots_reason_rate_limited"},
		{"wrapped flood wait", errors.New("userbotagent: op \"join_invite\" failed: join by invite: gave up after repeated FLOOD_WAIT retries: rpc error code 420: FLOOD_WAIT_5 (5)"), "cmd.joinallbots_reason_rate_limited"},
		{"unrecognized", errors.New("rpc error code 500: SOMETHING_ELSE_ENTIRELY"), "cmd.joinallbots_reason_unknown"},
	}
	for _, c := range cases {
		if got := joinFailureReasonKey(c.err); got != c.want {
			t.Errorf("%s: joinFailureReasonKey(%v) = %q, want %q", c.name, c.err, got, c.want)
		}
	}
}
