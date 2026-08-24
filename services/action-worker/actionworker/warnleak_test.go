package actionworker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestActionWarn_AutomatedDoesNotLeakInternalReason is the regression test
// for the live leak, 2026-08-21: the group saw "⚠️ link_spam: rubika.ir"
// and "⚠️ forwarded: forwarded message" — the Rule Engine's internal
// violation type and detail, which are built for the audit log and were
// never meant to be published. The user-facing text for an automated
// action comes from models.appendAutoNotice instead.
func TestActionWarn_AutomatedDoesNotLeakInternalReason(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})
	}))
	t.Cleanup(srv.Close)
	client := &telegramClient{token: "t", apiBase: srv.URL, httpClient: srv.Client(), log: logger.Nop()}
	w := &Worker{log: logger.Nop()}

	req := models.ActionRequest{
		GroupID: -100123, UserID: 456, Action: models.ActionWarn,
		Reason: "link_spam: rubika.ir", RuleName: "link_spam", RuleVersion: "v1",
	}
	if err := w.execute(t.Context(), client, req, nil); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Errorf("automated warn made %d Telegram call(s); want 0 — any send here "+
			"publishes the internal rule reason %q into the group", got, req.Reason)
	}
}

// TestActionWarn_AdminWarnStillSends pins the other side: a human admin's
// /warn has no RuleName, and the reason they typed is theirs to show.
func TestActionWarn_AdminWarnStillSends(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})
	}))
	t.Cleanup(srv.Close)
	client := &telegramClient{token: "t", apiBase: srv.URL, httpClient: srv.Client(), log: logger.Nop()}
	w := &Worker{log: logger.Nop()}

	req := models.ActionRequest{
		GroupID: -100123, UserID: 456, Action: models.ActionWarn,
		Reason: "spamming the chat",
	}
	if err := w.execute(t.Context(), client, req, nil); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got == 0 {
		t.Error("admin warn sent nothing; the admin's own reason must still reach the group")
	}
}
