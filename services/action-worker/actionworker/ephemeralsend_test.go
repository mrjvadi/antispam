package actionworker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// ephemeralTestClient serves a Telegram-shaped reply for a send, letting
// the caller decide which id fields come back.
func ephemeralTestClient(t *testing.T, result map[string]any, captured *map[string]string) *telegramClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if captured != nil {
			got := map[string]string{}
			for k := range r.Form {
				got[k] = r.Form.Get(k)
			}
			*captured = got
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	t.Cleanup(srv.Close)
	return &telegramClient{token: "test-token", apiBase: srv.URL, httpClient: srv.Client(), log: logger.Nop()}
}

// TestSendMessageWithOptions_EphemeralReturnsEphemeralID is the regression
// test for the bug that made this whole capability unusable: Telegram
// documents message_id as "0 for ephemeral messages" and puts the real
// handle in ephemeral_message_id. Reading only message_id made every
// successful ephemeral send look like a failure, so worker.go returned
// errSendReturnedNoMessageID and NATS redelivered — warning the offender
// again on every retry.
func TestSendMessageWithOptions_EphemeralReturnsEphemeralID(t *testing.T) {
	var params map[string]string
	c := ephemeralTestClient(t, map[string]any{"message_id": 0, "ephemeral_message_id": 4242}, &params)

	id, err := c.sendMessageWithOptions(t.Context(), -100123, "hello", SendOptions{ReceiverUserID: 555})
	if err != nil {
		t.Fatalf("sendMessageWithOptions: %v", err)
	}
	if id != 4242 {
		t.Errorf("id = %d, want the ephemeral_message_id 4242 — a zero here is what made "+
			"worker.go treat a successful ephemeral send as errSendReturnedNoMessageID", id)
	}
	if params["receiver_user_id"] != "555" {
		t.Errorf("receiver_user_id = %q, want %q — without it Telegram sends the notice to the whole group",
			params["receiver_user_id"], "555")
	}
}

// TestSendMessageWithOptions_NonEphemeralIgnoresEphemeralID pins the other
// half: the two ids are separate spaces, so an ordinary send must keep
// reporting message_id even if a server ever echoed both.
func TestSendMessageWithOptions_NonEphemeralIgnoresEphemeralID(t *testing.T) {
	c := ephemeralTestClient(t, map[string]any{"message_id": 77, "ephemeral_message_id": 4242}, nil)

	id, err := c.sendMessageWithOptions(t.Context(), -100123, "hello", SendOptions{})
	if err != nil {
		t.Fatalf("sendMessageWithOptions: %v", err)
	}
	if id != 77 {
		t.Errorf("id = %d, want message_id 77", id)
	}
}

// TestSendMessageWithOptions_NonEphemeralOmitsReceiver guards the wire
// shape of every existing send: receiver_user_id must not appear at all
// when unset, or ordinary group messages would silently become invisible
// to everyone but one person.
func TestSendMessageWithOptions_NonEphemeralOmitsReceiver(t *testing.T) {
	var params map[string]string
	c := ephemeralTestClient(t, map[string]any{"message_id": 77}, &params)

	if _, err := c.sendMessageWithOptions(t.Context(), -100123, "hello", SendOptions{}); err != nil {
		t.Fatalf("sendMessageWithOptions: %v", err)
	}
	if _, present := params["receiver_user_id"]; present {
		t.Error("receiver_user_id present on a non-ephemeral send — it must be omitted entirely")
	}
	if _, present := params["callback_query_id"]; present {
		t.Error("callback_query_id present on a non-ephemeral send — it must be omitted entirely")
	}
}
