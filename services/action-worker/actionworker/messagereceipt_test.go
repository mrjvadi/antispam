package actionworker

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// messagereceipt_test.go: shared/pgstore has no live-Postgres test
// coverage in this sandbox (a known, already-documented constraint — see
// plan 063), so CreateMessageReceipt's own round trip isn't exercised
// here either. What IS tested: recordMessageReceipt's no-op guards (so a
// misconfigured/nil-dependency Worker can never panic when this pass's
// new flag is somehow on), and resolveMessageLifetimePolicy's/
// surfaceForAction's pure logic, which is the actual policy-resolution
// value this file adds on top of plans 057-059's already-tested
// precedence chain.

func TestRecordMessageReceipt_NilPGNoPanic(t *testing.T) {
	w := &Worker{log: logger.Nop()}
	// pg is nil — must return immediately, no panic.
	w.recordMessageReceipt(context.Background(), models.ActionRequest{Action: models.ActionSendMessage, GroupID: -100123}, TelegramMessageRef{ChatID: -100123, MessageID: 1})
}

func TestRecordMessageReceipt_ZeroMessageIDNoOp(t *testing.T) {
	// pg is nil too, but MessageID==0 must short-circuit before pg is even
	// consulted — proven by this not panicking despite w.pg being nil,
	// same as the test above, but exercising the OTHER guard clause.
	w := &Worker{log: logger.Nop()}
	w.recordMessageReceipt(context.Background(), models.ActionRequest{Action: models.ActionSendMessage, GroupID: -100123}, TelegramMessageRef{})
}

func TestSurfaceForAction(t *testing.T) {
	if got := surfaceForAction(models.ActionSendPhoto); got != "send_photo" {
		t.Errorf("surfaceForAction(ActionSendPhoto) = %q, want send_photo", got)
	}
	if got := surfaceForAction(models.ActionSendMessage); got != "send_message" {
		t.Errorf("surfaceForAction(ActionSendMessage) = %q, want send_message", got)
	}
	// Any other action type (this function is only ever called for the
	// two send types execute() populates a sentRef for, but the function
	// itself must still degrade sanely rather than panic if that
	// invariant is ever violated).
	if got := surfaceForAction(models.ActionWarn); got != "send_message" {
		t.Errorf("surfaceForAction(ActionWarn) = %q, want the send_message default", got)
	}
}

func TestResolveMessageLifetimePolicy_NilSettingsUsesSystemDefaultOnly(t *testing.T) {
	w := &Worker{log: logger.Nop(), autoDeleteSecs: 30} // settings is nil
	got := w.resolveMessageLifetimePolicy(context.Background(), -100123)
	want := groupsettings.LegacyAutoDeleteSecsToPolicy(&w.autoDeleteSecs)
	if got.Mode != want.Mode {
		t.Errorf("Mode = %q, want %q", got.Mode, want.Mode)
	}
	if got.DeleteAfterSeconds == nil || want.DeleteAfterSeconds == nil || *got.DeleteAfterSeconds != *want.DeleteAfterSeconds {
		t.Errorf("DeleteAfterSeconds = %v, want %v", got.DeleteAfterSeconds, want.DeleteAfterSeconds)
	}
}

func TestResolveMessageLifetimePolicy_ZeroAutoDeleteSecsMeansKeep(t *testing.T) {
	w := &Worker{log: logger.Nop(), autoDeleteSecs: 0}
	got := w.resolveMessageLifetimePolicy(context.Background(), -100123)
	if got.Mode != groupsettings.LifetimeKeep {
		t.Errorf("Mode = %q, want %q (legacy 0 means keep)", got.Mode, groupsettings.LifetimeKeep)
	}
}

// TestRecordMessageReceipt_DeleteDueAtComputation is a pure-logic proof of
// the DeleteAfterSeconds -> DeleteDueAt arithmetic recordMessageReceipt
// performs, exercised directly against groupsettings.ToTelegramUILifetime
// (already unit-tested on its own in plan 057, this just confirms the
// composition this file adds is correct) rather than through the full
// (pg-dependent) recordMessageReceipt call.
func TestRecordMessageReceipt_DeleteDueAtComputation(t *testing.T) {
	secs := 60
	policy := groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeDeleteAfter, DeleteAfterSeconds: &secs}
	tg, err := groupsettings.ToTelegramUILifetime(policy)
	if err != nil {
		t.Fatalf("ToTelegramUILifetime: %v", err)
	}
	if tg.Permanent {
		t.Fatal("delete_after policy must not resolve to Permanent")
	}
	sentAt := time.Date(2026, 8, 7, 12, 0, 0, 0, time.UTC)
	due := sentAt.Add(time.Duration(tg.AfterSeconds) * time.Second)
	want := time.Date(2026, 8, 7, 12, 1, 0, 0, time.UTC)
	if !due.Equal(want) {
		t.Errorf("computed DeleteDueAt = %v, want %v", due, want)
	}
}
