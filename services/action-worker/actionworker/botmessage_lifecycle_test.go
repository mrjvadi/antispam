package actionworker

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestExecuteIdenticalBotMessageIsSuppressedInsideTTL(t *testing.T) {
	store := realPanelTimeoutTestRedis(t)
	client, requests := lifecycleTestServer(t)
	w := &Worker{log: logger.Nop(), store: store}
	req := models.ActionRequest{
		Action:  models.ActionSendMessage,
		GroupID: -time.Now().UnixNano(),
		Reason:  "duplicate spam warning",
	}

	if err := w.execute(context.Background(), client, req, nil); err != nil {
		t.Fatalf("first execute: %v", err)
	}
	if err := w.execute(context.Background(), client, req, nil); err != nil {
		t.Fatalf("duplicate execute: %v", err)
	}
	if got := requests.count("/sendMessage"); got != 1 {
		t.Fatalf("identical message sent %d times, want exactly 1", got)
	}
}

func TestExecuteIdenticalBotMessageAllowedAfterTTL(t *testing.T) {
	store := realPanelTimeoutTestRedis(t)
	req := models.ActionRequest{
		Action:  models.ActionSendMessage,
		GroupID: -time.Now().UnixNano(),
		Reason:  "repeat after cooldown",
	}

	fingerprint := botMessageFingerprint(req, req.Reason)
	claimed, err := store.TryClaimBotMessage(context.Background(), fingerprint, time.Second)
	if err != nil || !claimed {
		t.Fatalf("first claim = (%v, %v), want claimed", claimed, err)
	}
	time.Sleep(1100 * time.Millisecond)
	claimed, err = store.TryClaimBotMessage(context.Background(), fingerprint, time.Second)
	if err != nil || !claimed {
		t.Fatalf("claim after TTL = (%v, %v), want claimed again", claimed, err)
	}
}

func TestWarningDedupIsScopedToTargetUser(t *testing.T) {
	base := models.ActionRequest{Action: models.ActionWarn, GroupID: -100123, UserID: 11}
	other := base
	other.UserID = 22
	text := "forwarded message"

	if botMessageFingerprint(base, text) == botMessageFingerprint(other, text) {
		t.Fatal("identical warning text for different users shared one dedup fingerprint")
	}
	if botMessageFingerprint(base, text) != botMessageFingerprint(base, text) {
		t.Fatal("same warning for the same user did not produce a stable fingerprint")
	}
}

func TestDelayedDeleteDoesNotRemoveCommandImmediately(t *testing.T) {
	client, requests := lifecycleTestServer(t)
	w := &Worker{log: logger.Nop()}
	req := models.ActionRequest{
		Action:             models.ActionDelete,
		GroupID:            -100123,
		MessageID:          42,
		DeleteAfterSeconds: 1,
	}

	if err := w.execute(context.Background(), client, req, nil); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got := requests.count("/deleteMessage"); got != 0 {
		t.Fatalf("command deleted immediately; got %d delete calls", got)
	}
	if got := requests.waitForCount("/deleteMessage", 1, 3*time.Second); got != 1 {
		t.Fatalf("got %d delayed delete calls, want 1", got)
	}
}
