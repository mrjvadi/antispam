package gateway_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/natsclient"
)

// ── Method / content type (plan 012 §12 Phase B mandatory tests) ────────────

func TestWebhook_NonPOST_Returns405(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)

	r := httptest.NewRequest(http.MethodGet, "/webhook", nil)
	r.Header.Set("X-Telegram-Bot-Api-Secret-Token", "test-secret")
	w := httptest.NewRecorder()
	gw.HandleWebhook(w, r)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("got %d, want 405", w.Code)
	}
	if pub.count() != 0 {
		t.Error("must NOT publish a non-POST request")
	}
}

func TestWebhook_WrongContentType_Returns400(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)

	r := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(`{"update_id":1,"message":{}}`))
	r.Header.Set("Content-Type", "text/plain")
	r.Header.Set("X-Telegram-Bot-Api-Secret-Token", "test-secret")
	w := httptest.NewRecorder()
	gw.HandleWebhook(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("got %d, want 400", w.Code)
	}
	if pub.count() != 0 {
		t.Error("must NOT publish a wrong-content-type request")
	}
}

// ── Body size: exact-limit / limit+1 (plan 012 §12 Phase B mandatory tests) ─

func jsonUpdateOfSize(totalBytes int) string {
	// {"update_id":1,"message":{},"pad":"xxxx...xxx"} — pad the value so the
	// whole body lands at exactly totalBytes.
	const prefix = `{"update_id":1,"message":{},"pad":"`
	const suffix = `"}`
	padLen := totalBytes - len(prefix) - len(suffix)
	if padLen < 0 {
		padLen = 0
	}
	return prefix + strings.Repeat("x", padLen) + suffix
}

func TestWebhook_ExactLimitBody_Accepted(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)
	cancel := startPool(t, gw)
	defer cancel()

	body := jsonUpdateOfSize(natsclient.MaxRawUpdatePayloadBytes)
	if len(body) != natsclient.MaxRawUpdatePayloadBytes {
		t.Fatalf("fixture construction bug: body is %d bytes, want exactly %d", len(body), natsclient.MaxRawUpdatePayloadBytes)
	}

	w := httptest.NewRecorder()
	gw.HandleWebhook(w, post(body, "test-secret"))

	if w.Code != http.StatusOK {
		t.Errorf("got %d, want 200 (a body at exactly the cap must be accepted)", w.Code)
	}
	if pub.count() != 1 {
		t.Error("a body at exactly the cap must be published to NATS")
	}
}

func TestWebhook_LimitPlusOneBody_Returns413(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)
	cancel := startPool(t, gw)
	defer cancel()

	body := jsonUpdateOfSize(natsclient.MaxRawUpdatePayloadBytes + 1)

	w := httptest.NewRecorder()
	gw.HandleWebhook(w, post(body, "test-secret"))

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("got %d, want 413", w.Code)
	}
	if pub.count() != 0 {
		t.Error("an oversized body must never be published to NATS")
	}
}

// ── Structural preflight: deep JSON, kind count, unknown fields ────────────

func TestWebhook_DeeplyNestedJSON_Returns400(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)

	var b strings.Builder
	b.WriteString(`{"update_id":1,"message":`)
	for i := 0; i < 200; i++ {
		b.WriteString(`{"x":`)
	}
	b.WriteString(`1`)
	for i := 0; i < 200; i++ {
		b.WriteString(`}`)
	}
	b.WriteString(`}`)

	w := httptest.NewRecorder()
	gw.HandleWebhook(w, post(b.String(), "test-secret"))

	if w.Code != http.StatusBadRequest {
		t.Errorf("got %d, want 400 (nesting budget must reject this)", w.Code)
	}
	if pub.count() != 0 {
		t.Error("a JSON-bomb body must never be published to NATS")
	}
}

func TestWebhook_HugeFlatArray_Returns400(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)

	elems := make([]string, 20_000)
	for i := range elems {
		elems[i] = "0"
	}
	body := fmt.Sprintf(`{"update_id":1,"message":{"entities":[%s]}}`, strings.Join(elems, ","))

	w := httptest.NewRecorder()
	gw.HandleWebhook(w, post(body, "test-secret"))

	if w.Code != http.StatusBadRequest {
		t.Errorf("got %d, want 400 (array-length budget must reject this)", w.Code)
	}
	if pub.count() != 0 {
		t.Error("a huge-array body must never be published to NATS")
	}
}

func TestWebhook_DuplicateRecognizedKind_Returns400(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)

	// A single Update never legitimately carries both message and
	// callback_query — Telegram's own contract is exactly one kind per
	// Update.
	body := `{"update_id":1,"message":{},"callback_query":{}}`

	w := httptest.NewRecorder()
	gw.HandleWebhook(w, post(body, "test-secret"))

	if w.Code != http.StatusBadRequest {
		t.Errorf("got %d, want 400 (two recognized kinds in one Update must be rejected)", w.Code)
	}
	if pub.count() != 0 {
		t.Error("a duplicate-kind body must never be published to NATS")
	}
}

func TestWebhook_ZeroRecognizedKinds_Returns400(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)

	body := `{"update_id":1}`

	w := httptest.NewRecorder()
	gw.HandleWebhook(w, post(body, "test-secret"))

	if w.Code != http.StatusBadRequest {
		t.Errorf("got %d, want 400 (an Update with no recognized kind must be rejected)", w.Code)
	}
}

func TestWebhook_FutureUnknownField_DoesNotAloneCauseRejection(t *testing.T) {
	// plan 012 §12 Phase B's own expected outcome: "unknown future Telegram
	// field به‌تنهایی reject نمی‌شود" — a field this codebase doesn't
	// recognize yet must not, by itself, make the update invalid, since
	// Telegram can add new Update fields at any time.
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)
	cancel := startPool(t, gw)
	defer cancel()

	body := `{"update_id":1,"message":{},"some_future_field_bot_api_9_9":{"whatever":true}}`

	w := httptest.NewRecorder()
	gw.HandleWebhook(w, post(body, "test-secret"))

	if w.Code != http.StatusOK {
		t.Errorf("got %d, want 200 — an unrecognized extra field alone must not cause rejection", w.Code)
	}
	if pub.count() != 1 {
		t.Error("an update with one recognized kind plus an unknown extra field must still be published")
	}
}

// ── No echo of input/token in the response ──────────────────────────────────

func TestWebhook_ErrorResponses_NeverEchoInput(t *testing.T) {
	pub := &mockPub{}
	gw := newGW(t, 4, 64, pub)

	secretMarker := "super-secret-token-marker"
	bodyMarker := "attacker-controlled-body-marker-zzz"

	cases := []*http.Request{
		post(fmt.Sprintf(`{"update_id":1,"message":{"x":%q}}`, bodyMarker), "wrong-"+secretMarker),
		post(`not json at all `+bodyMarker, "test-secret"),
	}

	for _, r := range cases {
		w := httptest.NewRecorder()
		gw.HandleWebhook(w, r)
		respBody := w.Body.String()
		if strings.Contains(respBody, secretMarker) {
			t.Errorf("response echoed the secret token marker: %q", respBody)
		}
		if strings.Contains(respBody, bodyMarker) {
			t.Errorf("response echoed attacker-controlled body content: %q", respBody)
		}
	}
}
