package actionworker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/redis/go-redis/v9"
)

// realPanelTimeoutTestRedis mirrors shared/redisstore's own
// realVisibilityTestRedis(t) helper (localhost:6379, skip cleanly if
// unreachable) — action-worker has never needed a live-Redis test before
// this one, so there's no in-package helper to reuse yet.
func realPanelTimeoutTestRedis(t *testing.T) *redisstore.Store {
	t.Helper()
	addr := "localhost:6379"
	client := redis.NewClient(&redis.Options{Addr: addr, DialTimeout: time.Second})
	if err := client.Ping(context.Background()).Err(); err != nil {
		client.Close()
		t.Skipf("Redis not available: %v", err)
	}
	client.Close()
	return redisstore.New(addr, "", 0, 0, 0)
}

// telegramErrorTestServer returns a Telegram-shaped error response for
// every call — used to exercise handlePanelTimeoutTask's own Telegram
// error path without depending on the real Bot API.
func telegramErrorTestServer(t *testing.T, code int, description string) *telegramClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK) // Telegram returns 200 with ok:false, not a transport-level error
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":          false,
			"error_code":  code,
			"description": description,
		})
	}))
	t.Cleanup(srv.Close)
	return &telegramClient{
		token:      "test-token",
		apiBase:    srv.URL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
		log:        logger.Nop(),
	}
}

// TestHandlePanelTimeoutTask_AlreadyDeletedIsSuccess is the regression test
// for the live-test finding (2026-08-09, plan 069): pressing /panel's بستن
// (Close) button deletes the message and clears IsPanelActive, but an
// earlier button press's own still-pending panel_timeout task fires later,
// sees the flag already cleared, and tries to delete the already-deleted
// message — Telegram's "message to edit not found" must be treated as
// success (the desired end-state, panel closed, is already true), exactly
// like execute()'s own candidate-bot loop already treats
// ErrClassAlreadyApplied, not retried until it exhausts MaxDeliver and
// lands in the dead-letter queue (previously: 100% of these tasks did).
func TestHandlePanelTimeoutTask_AlreadyDeletedIsSuccess(t *testing.T) {
	store := realPanelTimeoutTestRedis(t)
	ctx := context.Background()

	// Unique per run so a leftover key from a previous run can't make
	// IsPanelActive return a stale true.
	chatID := time.Now().UnixNano()
	messageID := chatID + 1
	const botID = int64(999)

	client := telegramErrorTestServer(t, 400, "Bad Request: message to delete not found")

	w := &Worker{
		log:        logger.Nop(),
		auditWrite: func(ctx context.Context, e pgstore.AuditEntry) error { return nil },

		store: store,
		bots:  map[int64]*telegramClient{botID: client},
	}

	payload, err := json.Marshal(models.PanelTimeoutTask{
		ChatID: chatID, MessageID: messageID, BotID: botID, Text: "closed",
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	// Deliberately never call store.SetPanelActive — matches the real
	// sequence (Close already cleared it) exactly: IsPanelActive must
	// read false here.
	if err := w.handlePanelTimeoutTask(ctx, payload); err != nil {
		t.Fatalf("handlePanelTimeoutTask must treat an already-deleted panel as success, got error: %v", err)
	}
}

func TestHandlePanelTimeoutTask_DeletesIdlePanel(t *testing.T) {
	store := realPanelTimeoutTestRedis(t)
	client, requests := lifecycleTestServer(t)
	botID := client.botID()
	chatID := -time.Now().UnixNano()
	messageID := -chatID + 1
	w := &Worker{log: logger.Nop(), auditWrite: func(ctx context.Context, e pgstore.AuditEntry) error { return nil }, store: store, bots: map[int64]*telegramClient{botID: client}}
	payload, err := json.Marshal(models.PanelTimeoutTask{ChatID: chatID, MessageID: messageID, BotID: botID})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := w.handlePanelTimeoutTask(context.Background(), payload); err != nil {
		t.Fatalf("handle timeout: %v", err)
	}
	if got := requests.count("/deleteMessage"); got != 1 {
		t.Fatalf("idle panel delete calls = %d, want 1", got)
	}
}

func TestHandlePanelTimeoutTask_KeepsRecentlyActivePanel(t *testing.T) {
	store := realPanelTimeoutTestRedis(t)
	client, requests := lifecycleTestServer(t)
	botID := client.botID()
	chatID := -time.Now().UnixNano()
	messageID := -chatID + 2
	if err := store.SetPanelActive(context.Background(), chatID, messageID, time.Minute); err != nil {
		t.Fatalf("set active: %v", err)
	}
	w := &Worker{log: logger.Nop(), auditWrite: func(ctx context.Context, e pgstore.AuditEntry) error { return nil }, store: store, bots: map[int64]*telegramClient{botID: client}}
	payload, _ := json.Marshal(models.PanelTimeoutTask{ChatID: chatID, MessageID: messageID, BotID: botID})
	if err := w.handlePanelTimeoutTask(context.Background(), payload); err != nil {
		t.Fatalf("handle timeout: %v", err)
	}
	if got := requests.count("/deleteMessage"); got != 0 {
		t.Fatalf("active panel was deleted: %d calls", got)
	}
}

// TestHandlePanelTimeoutTask_RealFailureStillPropagates proves the fix
// above didn't overcorrect into swallowing every error — an unrelated
// failure (e.g. a genuinely retryable one) must still be returned so the
// scheduler's normal backoff/DLQ machinery keeps working for real
// problems.
func TestHandlePanelTimeoutTask_RealFailureStillPropagates(t *testing.T) {
	store := realPanelTimeoutTestRedis(t)
	ctx := context.Background()

	chatID := time.Now().UnixNano()
	messageID := chatID + 1
	const botID = int64(998)

	client := telegramErrorTestServer(t, 500, "Internal Server Error")

	w := &Worker{
		log:        logger.Nop(),
		auditWrite: func(ctx context.Context, e pgstore.AuditEntry) error { return nil },

		store: store,
		bots:  map[int64]*telegramClient{botID: client},
	}

	payload, err := json.Marshal(models.PanelTimeoutTask{
		ChatID: chatID, MessageID: messageID, BotID: botID, Text: "closed",
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	if err := w.handlePanelTimeoutTask(ctx, payload); err == nil {
		t.Fatal("a genuinely retryable Telegram failure must still be returned, not swallowed")
	}
}

// TestHandleDeleteMessageTask_AlreadyDeletedIsSuccess is the regression test
// for the same bug class as TestHandlePanelTimeoutTask_AlreadyDeletedIsSuccess
// above, found live 2026-09-05 testing /تنظیمات: taskTypeDeleteMessage backs
// the delayed command-cleanup delete (command_cleanup_secs) plus
// mutetracking.go/scheduledposts.go's own scheduled deletes, and an admin
// manually deleting their own command message before the delay elapses —
// completely ordinary — used to come back as a raw "message to delete not
// found" and get retried with backoff until it dead-lettered, unlike
// handlePanelTimeoutTask which already got this exact fix a session earlier.
func TestHandleDeleteMessageTask_AlreadyDeletedIsSuccess(t *testing.T) {
	ctx := context.Background()
	const botID = int64(997)
	client := telegramErrorTestServer(t, 400, "Bad Request: message to delete not found")
	w := &Worker{log: logger.Nop(), auditWrite: func(ctx context.Context, e pgstore.AuditEntry) error { return nil }, bots: map[int64]*telegramClient{botID: client}}

	payload, err := json.Marshal(deleteMessageTask{BotID: botID, ChatID: 1, MessageID: 2})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if err := w.handleDeleteMessageTask(ctx, payload); err != nil {
		t.Fatalf("handleDeleteMessageTask must treat an already-deleted message as success, got error: %v", err)
	}
}

// TestHandleDeleteMessageTask_RealFailureStillPropagates mirrors
// TestHandlePanelTimeoutTask_RealFailureStillPropagates — the fix above
// must not swallow a genuinely retryable failure.
func TestHandleDeleteMessageTask_RealFailureStillPropagates(t *testing.T) {
	ctx := context.Background()
	const botID = int64(996)
	client := telegramErrorTestServer(t, 500, "Internal Server Error")
	w := &Worker{log: logger.Nop(), auditWrite: func(ctx context.Context, e pgstore.AuditEntry) error { return nil }, bots: map[int64]*telegramClient{botID: client}}

	payload, err := json.Marshal(deleteMessageTask{BotID: botID, ChatID: 1, MessageID: 2})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if err := w.handleDeleteMessageTask(ctx, payload); err == nil {
		t.Fatal("a genuinely retryable Telegram failure must still be returned, not swallowed")
	}
}
