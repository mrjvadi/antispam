package telegramapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestFetchJSON_HappyPath(t *testing.T) {
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"id":123,"username":"testbot"}}`))
	}))
	defer srv.Close()

	result, err := FetchJSON(context.Background(), srv.Client(), srv.URL, "test-token", "getMe", nil, time.Second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotPath != "/bottest-token/getMe" {
		t.Errorf("path = %q, want /bottest-token/getMe", gotPath)
	}
	if gotQuery != "" {
		t.Errorf("query = %q, want empty (nil query passed)", gotQuery)
	}
	var decoded struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal(result, &decoded); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if decoded.ID != 123 || decoded.Username != "testbot" {
		t.Errorf("decoded = %+v, want {123 testbot}", decoded)
	}
}

func TestFetchJSON_QueryEncoded(t *testing.T) {
	var gotQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer srv.Close()

	q := url.Values{}
	q.Set("chat_id", "-100123")
	q.Set("user_id", "456")
	if _, err := FetchJSON(context.Background(), srv.Client(), srv.URL, "tok", "getChatMember", q, time.Second); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotQuery.Get("chat_id") != "-100123" || gotQuery.Get("user_id") != "456" {
		t.Errorf("query = %v, want chat_id=-100123&user_id=456", gotQuery)
	}
}

func TestFetchJSON_NotOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":false,"description":"Bad Request: chat not found"}`))
	}))
	defer srv.Close()

	_, err := FetchJSON(context.Background(), srv.Client(), srv.URL, "tok", "getChat", nil, time.Second)
	if err == nil {
		t.Fatal("expected an error for ok:false")
	}
	if !strings.Contains(err.Error(), "chat not found") {
		t.Errorf("error = %v, want it to mention the Telegram description", err)
	}
}

func TestFetchJSON_MalformedEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`not json at all`))
	}))
	defer srv.Close()

	if _, err := FetchJSON(context.Background(), srv.Client(), srv.URL, "tok", "getMe", nil, time.Second); err == nil {
		t.Fatal("expected an error for a malformed response body")
	}
}

func TestFetchJSON_TokenRedactedInTransportError(t *testing.T) {
	// A closed server guarantees a transport-level error (connection
	// refused), exercising the redact.Err(err, token) path.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()

	const secretToken = "123456:AAsecrettokenvalue"
	_, err := FetchJSON(context.Background(), http.DefaultClient, url, secretToken, "getMe", nil, 500*time.Millisecond)
	if err == nil {
		t.Fatal("expected a transport error against a closed server")
	}
	if strings.Contains(err.Error(), secretToken) {
		t.Errorf("error leaked the raw bot token: %v", err)
	}
}

func TestFetchJSON_ZeroTimeoutFallsBackToDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":null}`))
	}))
	defer srv.Close()

	// timeout: 0 must not mean "already expired" — DefaultTimeout (8s) is
	// used instead, so this ordinary fast round trip must still succeed.
	if _, err := FetchJSON(context.Background(), srv.Client(), srv.URL, "tok", "getMe", nil, 0); err != nil {
		t.Fatalf("unexpected error with zero timeout: %v", err)
	}
}
