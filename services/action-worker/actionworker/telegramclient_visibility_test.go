package actionworker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// getMeTestServer returns a telegramClient whose only endpoint is a getMe
// stub (unlike telegramClientTestServer in telegramclient_test.go, which
// always answers `{"ok":true,"result":true}` — too shapeless for getMe's own
// User-object result), returning the given id/can_read_all_group_messages.
func getMeTestServer(t *testing.T, id int64, canReadAll bool) *telegramClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		result := struct {
			ID                      int64 `json:"id"`
			IsBot                   bool  `json:"is_bot"`
			CanReadAllGroupMessages bool  `json:"can_read_all_group_messages"`
		}{ID: id, IsBot: true, CanReadAllGroupMessages: canReadAll}
		resultJSON, err := json.Marshal(result)
		if err != nil {
			t.Fatalf("marshal fixture result: %v", err)
		}
		resp := struct {
			OK     bool            `json:"ok"`
			Result json.RawMessage `json:"result"`
		}{OK: true, Result: resultJSON}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)

	return &telegramClient{
		token:      "test-token",
		apiBase:    srv.URL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
		log:        logger.Nop(),
	}
}

// TestCanReadAllGroupMessages_ParsedFromSameGetMeCall covers plan 011 §4.3 /
// plan 051's own capture point: can_read_all_group_messages must come from
// getMe's own response, parsed from the exact same call botID() already
// makes — not a guess, not a second API round trip.
func TestCanReadAllGroupMessages_ParsedFromSameGetMeCall(t *testing.T) {
	c := getMeTestServer(t, 999, true)

	value, known := c.canReadAllGroupMessages()
	if !known {
		t.Fatal("known = false after a successful getMe call, want true")
	}
	if !value {
		t.Error("value = false, want true (server reported can_read_all_group_messages=true)")
	}
	// botID() must have been populated by the same call, proving no second
	// round trip was needed to also get can_read_all_group_messages.
	if c.cachedID != 999 {
		t.Errorf("cachedID = %d, want 999 — canReadAllGroupMessages() should reuse botID()'s own getMe call", c.cachedID)
	}
}

func TestCanReadAllGroupMessages_FalseValueIsDistinguishableFromUnknown(t *testing.T) {
	c := getMeTestServer(t, 1000, false)

	value, known := c.canReadAllGroupMessages()
	if !known {
		t.Fatal("known = false after a successful getMe call, want true")
	}
	if value {
		t.Error("value = true, want false (server reported can_read_all_group_messages=false)")
	}
}

// TestCanReadAllGroupMessages_UnknownBeforeAnySuccessfulGetMe covers the
// "never confused with a real false" contract: a client whose getMe call
// never succeeded must report known=false, not a silently-false value a
// caller could mistake for "privacy mode enabled".
func TestCanReadAllGroupMessages_UnknownBeforeAnySuccessfulGetMe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := &telegramClient{
		token:      "test-token",
		apiBase:    srv.URL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
		log:        logger.Nop(),
	}

	value, known := c.canReadAllGroupMessages()
	if known {
		t.Error("known = true despite getMe never succeeding")
	}
	if value {
		t.Error("value = true despite getMe never succeeding")
	}
}
