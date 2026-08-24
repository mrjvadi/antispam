package utilitymarket

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestUtilityCommandCleanupIsDelayed(t *testing.T) {
	event := models.UtilityEvent{TextEvent: models.TextEvent{ChatID: -1001, UserID: 7, MessageID: 99}}
	req, ok := utilityCommandCleanup(event, 60)
	if !ok || req.Action != models.ActionDelete || req.MessageID != 99 || req.DeleteAfterSeconds != 60 {
		t.Fatalf("cleanup = (%+v, %v), want delayed delete for utility invocation", req, ok)
	}
	if _, ok := utilityCommandCleanup(event, -1); ok {
		t.Fatal("negative cleanup duration must preserve the utility command")
	}
}
