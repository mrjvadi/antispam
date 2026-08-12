package actionworker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// chatstatussweep_test.go covers plan 050's getChatFullInfo client method —
// same httptest-against-a-fake-Bot-API pattern as
// adminreconcile_test.go's TestGetChatAdministrators_* tests.

func TestGetChatFullInfo_ParsesAllFiveFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{
			"id": -100123,
			"type": "supergroup",
			"join_by_request": true,
			"has_visible_history": false,
			"slow_mode_delay": 30,
			"has_aggressive_anti_spam_enabled": true,
			"unrestrict_boost_count": 5
		}}`))
	}))
	defer srv.Close()

	c := &telegramClient{token: "test-token", apiBase: srv.URL, httpClient: srv.Client(), log: logger.Nop()}
	info, err := c.getChatFullInfo(context.Background(), -100123)
	if err != nil {
		t.Fatalf("getChatFullInfo: %v", err)
	}
	want := chatFullInfoStatus{
		JoinByRequest:                true,
		HasVisibleHistory:            false,
		SlowModeDelay:                30,
		HasAggressiveAntiSpamEnabled: true,
		UnrestrictBoostCount:         5,
	}
	if info != want {
		t.Errorf("getChatFullInfo = %+v, want %+v", info, want)
	}
}

func TestGetChatFullInfo_MissingOptionalFieldsZeroValue(t *testing.T) {
	// A private group (or a group where these admin-only fields aren't
	// visible to this bot) simply omits them from the JSON rather than
	// sending false/0/null explicitly — Telegram's own documented
	// behavior for optional ChatFullInfo fields. Confirms that omission
	// unmarshals to the Go zero value, not an error.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"id": -100456, "type": "group"}}`))
	}))
	defer srv.Close()

	c := &telegramClient{token: "test-token", apiBase: srv.URL, httpClient: srv.Client(), log: logger.Nop()}
	info, err := c.getChatFullInfo(context.Background(), -100456)
	if err != nil {
		t.Fatalf("getChatFullInfo: %v", err)
	}
	if info != (chatFullInfoStatus{}) {
		t.Errorf("getChatFullInfo = %+v, want zero value", info)
	}
}

func TestGetChatFullInfo_TelegramErrorSurfaces(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`))
	}))
	defer srv.Close()

	c := &telegramClient{token: "test-token", apiBase: srv.URL, httpClient: srv.Client(), log: logger.Nop()}
	if _, err := c.getChatFullInfo(context.Background(), -100999); err == nil {
		t.Error("expected a telegram error for chat not found, got nil")
	}
}

func TestGetChatFullInfo_UnmarshalErrorSurfaces(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":[1,2,3]}`))
	}))
	defer srv.Close()

	c := &telegramClient{token: "test-token", apiBase: srv.URL, httpClient: srv.Client(), log: logger.Nop()}
	if _, err := c.getChatFullInfo(context.Background(), -100123); err == nil {
		t.Error("expected an unmarshal error for a non-object result, got nil")
	}
}
