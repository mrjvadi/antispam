package cmdhandler

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestWithCommandCleanupDelay(t *testing.T) {
	req := models.ActionRequest{Action: models.ActionDelete, MessageID: 42, Reason: "command message cleanup"}

	got, publish := withCommandCleanupDelay(req, 60)
	if !publish || got.DeleteAfterSeconds != 60 {
		t.Fatalf("configured cleanup = (%+v, %v), want 60-second delayed publish", got, publish)
	}

	if _, publish = withCommandCleanupDelay(req, 0); publish {
		t.Fatal("zero cleanup must keep the command instead of publishing a delete")
	}
}
