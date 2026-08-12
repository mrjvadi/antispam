package actionworker

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// actionoutcome_test.go covers plan 041 (Plan 011 Phase B, sub-step 2):
// ActionOutcomeEvent.

func TestOutcomeFromTelegramResult(t *testing.T) {
	if got := outcomeFromTelegramResult("ok"); got != "succeeded" {
		t.Errorf("outcomeFromTelegramResult(ok) = %q, want succeeded", got)
	}
	if got := outcomeFromTelegramResult("already_applied"); got != "already_applied" {
		t.Errorf("outcomeFromTelegramResult(already_applied) = %q, want already_applied", got)
	}
}

// TestPublishActionOutcome_NilPubNoPanic proves publishActionOutcome is
// safe to call from finish()/the ErrClassPermanent branch even when this
// Worker has no publisher configured (matching emitBehaviorSignalDirect's
// own nil-guard convention) — the actual proof this can't panic a real
// action's completion path just because analytics publishing isn't wired.
func TestPublishActionOutcome_NilPubNoPanic(t *testing.T) {
	w := &Worker{log: logger.Nop()}
	w.publishActionOutcome(context.Background(), models.ActionRequest{GroupID: -100123, Action: models.ActionDelete}, "succeeded", "", 0)
}

func TestSourceForAction(t *testing.T) {
	if got := sourceForAction(models.ActionRequest{RuleName: "forwarded"}); got != "rule" {
		t.Errorf("sourceForAction with RuleName set = %q, want rule", got)
	}
	if got := sourceForAction(models.ActionRequest{}); got != "admin_command" {
		t.Errorf("sourceForAction without RuleName = %q, want admin_command", got)
	}
}

func TestAffectedCountFor(t *testing.T) {
	if got := affectedCountFor(models.ActionRequest{}); got != 1 {
		t.Errorf("affectedCountFor with no MessageIDs = %d, want 1", got)
	}
	if got := affectedCountFor(models.ActionRequest{MessageIDs: []int64{1, 2, 3}}); got != 3 {
		t.Errorf("affectedCountFor with 3 MessageIDs = %d, want 3", got)
	}
}
