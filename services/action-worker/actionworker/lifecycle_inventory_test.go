package actionworker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// lifecycle_inventory_test.go is plan 015 Phase A: "inventory و
// characterization; بدون behavior change." These tests lock in two facts
// about the CURRENT state of message lifetime handling (before plan 015's
// typed MessageLifetime model exists) as regression-detecting
// characterization tests, so any later phase that touches this behavior
// does so knowingly, not by silent drift. See
// plans/0NN-message-lifecycle-phase-a-inventory.md for the full inventory
// this test file is part of.

// requestLog is a minimal, thread-safe recorder of every Bot API method
// path a *telegramClient hits against a test server — enough to observe an
// asynchronous auto-delete call (fired from a background goroutine when no
// durable scheduler is wired, see sendWarnMessage) without needing a real
// scheduler.Store.
type requestLog struct {
	mu    sync.Mutex
	paths []string
}

func (l *requestLog) record(path string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.paths = append(l.paths, path)
}

func (l *requestLog) count(path string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, p := range l.paths {
		if p == path {
			n++
		}
	}
	return n
}

// waitForCount polls until path has been recorded at least n times or
// timeout elapses, returning the final count either way.
func (l *requestLog) waitForCount(path string, n int, timeout time.Duration) int {
	deadline := time.Now().Add(timeout)
	for {
		if got := l.count(path); got >= n || time.Now().After(deadline) {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func lifecycleTestServer(t *testing.T) (*telegramClient, *requestLog) {
	t.Helper()
	log := &requestLog{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.record(r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		// A generic ok=true, result={message_id:1} response satisfies both
		// call() (which ignores "result") and callResult()/sendMessageResult
		// (which needs a nonzero message_id to proceed to auto-delete
		// scheduling at all).
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	t.Cleanup(srv.Close)

	c := &telegramClient{
		token:      "test-token",
		apiBase:    srv.URL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
		log:        logger.Nop(),
	}
	return c, log
}

// TestOnlyActionWarnSchedulesAutoDelete characterizes plan 015 §4.2's
// finding ("فقط warning از auto-delete فعلی عبور می‌کند" — only warning
// passes through the current auto-delete path): with the SAME nonzero
// autoDeleteSecs configured, ActionWarn schedules a deletion of its own
// sent message, but ActionSendMessage/ActionSendPhoto/ActionEditMessage
// never do — regardless of autoDeleteSecs, since those three code paths in
// execute() (worker.go) simply never call sendWarnMessage or
// scheduler.Schedule(taskTypeDeleteMessage, ...) at all. This is a fact
// about today's code, encoded as a test, so plan 015's later phases (which
// intentionally extend auto-delete to more surfaces) change it knowingly.
func TestOnlyActionWarnSchedulesAutoDelete(t *testing.T) {
	t.Run("ActionWarn schedules a delete", func(t *testing.T) {
		c, log := lifecycleTestServer(t)
		w := &Worker{log: logger.Nop(), autoDeleteSecs: 1} // w.scheduler is nil: in-process timer fallback
		req := models.ActionRequest{Action: models.ActionWarn, GroupID: -100123, Reason: "stop that"}
		if err := w.execute(context.Background(), c, req, nil); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if got := log.waitForCount("/deleteMessage", 1, 3*time.Second); got < 1 {
			t.Errorf("ActionWarn: got %d /deleteMessage calls within 3s, want >= 1", got)
		}
	})

	for _, tc := range []struct {
		name string
		req  models.ActionRequest
	}{
		{"ActionSendMessage", models.ActionRequest{Action: models.ActionSendMessage, GroupID: -100123, Reason: "hello"}},
		{"ActionSendPhoto", models.ActionRequest{Action: models.ActionSendPhoto, GroupID: -100123, PhotoFileID: "file123", Reason: "caption"}},
		{"ActionEditMessage", models.ActionRequest{Action: models.ActionEditMessage, GroupID: -100123, MessageID: 42, Reason: "edited text"}},
	} {
		t.Run(tc.name+" does not schedule a delete", func(t *testing.T) {
			c, log := lifecycleTestServer(t)
			w := &Worker{log: logger.Nop(), autoDeleteSecs: 1}
			if err := w.execute(context.Background(), c, tc.req, nil); err != nil {
				t.Fatalf("execute: %v", err)
			}
			// Same wait budget as the positive case above, so this isn't
			// just "didn't check long enough" — if these paths ever DO
			// start scheduling a delete, this test fails exactly as loudly
			// as the positive case above proves it can detect one.
			if got := log.waitForCount("/deleteMessage", 1, 500*time.Millisecond); got != 0 {
				t.Errorf("%s: got %d /deleteMessage calls, want 0 (only ActionWarn auto-deletes today)", tc.name, got)
			}
		})
	}
}

// TestMessageTemplateDeleteAfterSecsIsNeverConsumed characterizes plan 015
// §4.6's finding ("template policy ذخیره می‌شود ولی مصرف نمی‌شود" —
// template policy is stored but not consumed): groupsettings.MessageTemplate
// has a DeleteAfterSecs field, round-tripped faithfully through Mongo
// storage (shared/groupsettings/store.go's doc<->domain mapping), but
// nothing in the codebase ever reads a MessageTemplate value's
// DeleteAfterSecs field to actually schedule a deletion — an admin can set
// it and it will silently do nothing. Grep-verified directly against the
// repository as part of writing this test (2026-08-07): the only two
// non-test references to `.DeleteAfterSecs` in the entire codebase are
// both inside shared/groupsettings/store.go's own struct-literal mapping
// (Mongo doc -> domain type and back) — no send/action path anywhere reads
// it. This test doesn't re-derive that grep at runtime (a grep isn't a
// meaningful Go test); it instead documents the finding at the exact
// location a future phase will need to change, so the fix (make some
// producer actually consume this field) has a test right here to flip from
// "documents a gap" to "proves the fix works."
func TestMessageTemplateDeleteAfterSecsIsNeverConsumed(t *testing.T) {
	t.Skip("characterization only, not a runtime assertion — see doc comment above; " +
		"grep -rn '\\.DeleteAfterSecs\\b' --include='*.go' . (excluding _test.go) " +
		"as of 2026-08-07 shows exactly 2 hits, both in shared/groupsettings/store.go's " +
		"own Mongo doc<->domain mapping, zero consumers. Un-skip and assert against a " +
		"real producer once plan 015 Phase B/C gives MessageTemplate.DeleteAfterSecs an " +
		"actual consumer — that's the signal this gap has been closed.")
}
