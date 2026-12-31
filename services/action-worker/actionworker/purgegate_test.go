package actionworker

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// Final-gate purge contract (fix-INSPECTOR.md P0-3): a legitimate small
// count purge published per author (AuthorID + producer + actor +
// decision) executes instead of unknown_blocked; a purge carrying no
// author still blocks fail-closed, and a purge whose author is immune
// blocks at this gate even if the producer forgot its own check.
func TestGate_PurgePerAuthorPassesAuthorlessAndImmuneBlock(t *testing.T) {
	w, ft, audits := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	msg := handleReq(t, w, models.ActionRequest{
		GroupID: -1001, UserID: 45, AuthorID: 45, Action: models.ActionPurge,
		MessageIDs: []int64{497, 498}, ActorID: 9,
		Producer: "command-handler/purge", DecisionID: "cmd:-1001:500:purge:45",
		Reason: "cmd:purge by admin:9",
	})
	if !msg.acked || msg.naked {
		t.Fatalf("per-author purge acked=%v naked=%v", msg.acked, msg.naked)
	}
	if ft.count("deleteMessages") != 1 {
		t.Fatalf("per-author purge deleteMessages calls=%d, want 1 (not unknown_blocked)", ft.count("deleteMessages"))
	}
	for _, e := range *audits {
		if e.Metadata["outcome"] == "unknown_blocked" {
			t.Fatalf("legitimate per-author purge unknown_blocked: %+v", e)
		}
	}

	// Authorless purge (the old count-purge shape): fail-closed.
	w2, ft2, audits2 := gateWorker(t, groupsettings.ImmunityNotImmune, groupsettings.ImmunityReasonNotImmune)
	handleReq(t, w2, models.ActionRequest{
		GroupID: -1001, Action: models.ActionPurge,
		MessageIDs: []int64{497, 498}, ActorID: 9,
		Producer: "command-handler/purge", DecisionID: "cmd:-1001:500:purge",
		Reason: "cmd:purge by admin:9",
	})
	if ft2.count("deleteMessages") != 0 {
		t.Fatal("authorless purge executed")
	}
	foundUnknown := false
	for _, e := range *audits2 {
		if e.Metadata["outcome"] == "unknown_blocked" {
			foundUnknown = true
		}
	}
	if !foundUnknown {
		t.Fatalf("authorless purge not recorded unknown_blocked: %+v", *audits2)
	}

	// Immune author: blocked here regardless of producer.
	w3, ft3, _ := gateWorker(t, groupsettings.ImmunityImmune, groupsettings.ImmunityReasonVIP)
	handleReq(t, w3, models.ActionRequest{
		GroupID: -1001, UserID: 42, AuthorID: 42, Action: models.ActionPurge,
		MessageIDs: []int64{494}, ActorID: 9,
		Producer: "command-handler/purge", DecisionID: "cmd:-1001:500:purge:42",
		Reason: "cmd:purge by admin:9",
	})
	if ft3.count("deleteMessages") != 0 {
		t.Fatal("purge of immune author's messages executed")
	}
}
