package actionworker

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// promotecustomtitle_test.go covers setCustomTitleWithRetry — a real,
// live-confirmed Telegram quirk (2026-09-02, via /joinallbots's own
// promote-then-tag flow): promoteChatMember can return success before
// Telegram's own admin list has actually propagated, so the very next
// setChatAdministratorCustomTitle call rejects with "user is not an
// administrator" even though the promotion genuinely just succeeded.

// customTitleTestServer replies with the given sequence of (code,
// description) pairs, one per call, then repeats the last entry for any
// call beyond the sequence's length — lets a test script "fail twice, then
// succeed" without a real Telegram round trip.
func customTitleTestServer(t *testing.T, responses []struct {
	code int
	desc string
}) (*telegramClient, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(calls.Add(1)) - 1
		if i >= len(responses) {
			i = len(responses) - 1
		}
		resp := responses[i]
		w.Header().Set("Content-Type", "application/json")
		if resp.code == 200 {
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":false,"error_code":` + strconv.Itoa(resp.code) + `,"description":"` + resp.desc + `"}`))
	}))
	t.Cleanup(srv.Close)

	c := &telegramClient{
		token:      "test-token",
		apiBase:    srv.URL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
		log:        logger.Nop(),
	}
	return c, &calls
}

func TestSetCustomTitleWithRetry_RetriesOnPropagationLagThenSucceeds(t *testing.T) {
	client, calls := customTitleTestServer(t, []struct {
		code int
		desc string
	}{
		{400, "Bad Request: user is not an administrator"},
		{400, "Bad Request: user is not an administrator"},
		{200, ""},
	})
	// Avoid slowing the suite down with the real 700ms production delay.
	oldDelay := customTitleRetryDelay
	customTitleRetryDelay = 1 * time.Millisecond
	defer func() { customTitleRetryDelay = oldDelay }()

	w := &Worker{log: logger.Nop()}
	err := w.setCustomTitleWithRetry(t.Context(), client, -100123, 555, "Helper")
	if err != nil {
		t.Fatalf("expected eventual success, got %v", err)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("expected 3 calls (2 failures + 1 success), got %d", got)
	}
}

func TestSetCustomTitleWithRetry_GivesUpAfterMaxAttempts(t *testing.T) {
	client, calls := customTitleTestServer(t, []struct {
		code int
		desc string
	}{
		{400, "Bad Request: user is not an administrator"},
	})
	oldDelay := customTitleRetryDelay
	customTitleRetryDelay = 1 * time.Millisecond
	defer func() { customTitleRetryDelay = oldDelay }()

	w := &Worker{log: logger.Nop()}
	err := w.setCustomTitleWithRetry(t.Context(), client, -100123, 555, "Helper")
	if err == nil {
		t.Fatal("expected an error after exhausting retries, got nil")
	}
	if got := calls.Load(); got != int32(customTitleMaxRetries) {
		t.Fatalf("expected exactly %d calls, got %d", customTitleMaxRetries, got)
	}
}

func TestSetCustomTitleWithRetry_DoesNotRetryADifferentError(t *testing.T) {
	client, calls := customTitleTestServer(t, []struct {
		code int
		desc string
	}{
		{400, "Bad Request: CHAT_ADMIN_INVITE_REQUIRED"},
	})

	w := &Worker{log: logger.Nop()}
	err := w.setCustomTitleWithRetry(t.Context(), client, -100123, 555, "a title that is way too long for telegram")
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("a non-propagation-lag error must not be retried — expected exactly 1 call, got %d", got)
	}
}
