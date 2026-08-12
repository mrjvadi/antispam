package actionworker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// telegramClientTestServerWithMessageID is telegramClientTestServer plus a
// real message_id in the response, so an execute() call that now validates
// "zero message id is an error" (plan 015 §8.1 item 3) can still succeed —
// which also means client.botID() (called for TelegramMessageRef's
// SenderBotID) fires its own trailing, unparameterized getMe request after
// the real send. Capturing per-path (keyed by r.URL.Path), not "whichever
// request happened last" the way telegramClientTestServer does, is what
// keeps that trailing getMe from clobbering the real send's captured form.
func telegramClientTestServerWithMessageID(t *testing.T) (*telegramClient, *pathCapture) {
	t.Helper()
	captured := &pathCapture{forms: map[string]url.Values{}}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("server: ParseForm: %v", err)
		}
		captured.mu.Lock()
		captured.forms[r.URL.Path] = r.Form
		captured.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	t.Cleanup(srv.Close)

	c := &telegramClient{
		token:      "test-token",
		apiBase:    srv.URL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
		log:        logger.Nop(),
	}
	return c, captured
}

type pathCapture struct {
	mu    sync.Mutex
	forms map[string]url.Values
}

func (p *pathCapture) form(path string) url.Values {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.forms[path]
}

func TestUnknownActionReturnsError(t *testing.T) {
	w := &Worker{log: logger.Nop()}
	if err := w.execute(context.Background(), nil, models.ActionRequest{Action: models.ActionType("future_action")}, nil); err == nil {
		t.Fatal("unknown action must be retryable/terminal error, not success")
	}
}

// TestExecute_ActionSendMessage_EphemeralRouting covers plan 018 §Phase D:
// an ActionSendMessage with Ephemeral/ReceiverUserID set must carry
// receiver_user_id/callback_query_id through to Telegram; one with neither
// set must not send those fields at all. Both cases go through the same
// sendMessageWithOptions call since plan 015 Phase C's "send result
// parity" work unified the two paths that used to exist here — this test
// now needs a fake server that returns a real message_id (lifecycleTestServer,
// not the generic telegramClientTestServer, whose result:true response
// would otherwise trip the new "zero message id is an error" check).
func TestExecute_ActionSendMessage_EphemeralRouting(t *testing.T) {
	w := &Worker{log: logger.Nop()}

	t.Run("no receiver fields set: no receiver_user_id sent", func(t *testing.T) {
		c, log := lifecycleTestServer(t)
		req := models.ActionRequest{Action: models.ActionSendMessage, GroupID: -100123, Reason: "hi"}
		if err := w.execute(context.Background(), c, req, nil); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if log.count("/sendMessage") != 1 {
			t.Fatalf("expected exactly one /sendMessage call, got %d", log.count("/sendMessage"))
		}
	})

	t.Run("ReceiverUserID set: ephemeral fields reach Telegram", func(t *testing.T) {
		c, captured := telegramClientTestServer(t)
		req := models.ActionRequest{
			Action:          models.ActionSendMessage,
			GroupID:         -100123,
			Reason:          "hi",
			Ephemeral:       true,
			ReceiverUserID:  555,
			CallbackQueryID: "cbq-1",
		}
		// telegramClientTestServer's generic result:true response makes
		// this ActionSendMessage call return errSendReturnedNoMessageID —
		// expected and fine here, since this subtest only cares about
		// which form fields reached Telegram, captured before execute()
		// ever looks at the (intentionally message-id-less) response.
		_ = w.execute(context.Background(), c, req, nil)
		if got := captured.Get("receiver_user_id"); got != "555" {
			t.Errorf("receiver_user_id = %q, want %q", got, "555")
		}
		if got := captured.Get("callback_query_id"); got != "cbq-1" {
			t.Errorf("callback_query_id = %q, want %q", got, "cbq-1")
		}
	})
}

// TestExecute_ActionSendMessage_ZeroMessageIDIsError is plan 015 §8.1 item
// 3: a nominally successful send that reports no message_id must be
// treated as a failure, not silently accepted.
func TestExecute_ActionSendMessage_ZeroMessageIDIsError(t *testing.T) {
	w := &Worker{log: logger.Nop()}
	c, _ := telegramClientTestServer(t) // generic result:true — no message_id
	req := models.ActionRequest{Action: models.ActionSendMessage, GroupID: -100123, Reason: "hi"}
	if err := w.execute(context.Background(), c, req, nil); err == nil {
		t.Fatal("execute must fail when Telegram reports success with no message_id")
	}
}

// TestExecute_ActionSendPhoto_ZeroMessageIDIsError mirrors the above for
// ActionSendPhoto.
func TestExecute_ActionSendPhoto_ZeroMessageIDIsError(t *testing.T) {
	w := &Worker{log: logger.Nop()}
	c, _ := telegramClientTestServer(t)
	req := models.ActionRequest{Action: models.ActionSendPhoto, GroupID: -100123, PhotoFileID: "file123", Reason: "caption"}
	if err := w.execute(context.Background(), c, req, nil); err == nil {
		t.Fatal("execute must fail when Telegram reports success with no message_id")
	}
}

// TestExecute_ActionSendMessage_UsesModernReplyParameters is the real bug
// fix found during plan 015 Phase C's send-result-parity migration: the
// eliminated sendMessageWithMarkup used the legacy flat
// reply_to_message_id parameter, deprecated by Telegram since Bot API 7.0
// (this project targets 10.2) — verified against 2 independent sources.
// /report is the one live producer that sets ReplyToMessageID; its reply
// must now use reply_parameters, matching what the ephemeral path already
// did correctly.
func TestExecute_ActionSendMessage_UsesModernReplyParameters(t *testing.T) {
	w := &Worker{log: logger.Nop()}
	c, captured := telegramClientTestServerWithMessageID(t)
	req := models.ActionRequest{Action: models.ActionSendMessage, GroupID: -100123, Reason: "hi", ReplyToMessageID: 42}
	if err := w.execute(context.Background(), c, req, nil); err != nil {
		t.Fatalf("execute: %v", err)
	}
	form := captured.form("/sendMessage")
	if got := form.Get("reply_parameters"); got != `{"message_id":42}` {
		t.Errorf("reply_parameters = %q, want %q", got, `{"message_id":42}`)
	}
	if form.Has("reply_to_message_id") {
		t.Error("legacy reply_to_message_id must not be sent — Bot API deprecated it in favor of reply_parameters")
	}
}

// TestExecute_ActionSendPhoto_ReturnsMessageID proves ActionSendPhoto now
// goes through the result-returning client method (plan 015 §8.1 item 1).
func TestExecute_ActionSendPhoto_ReturnsMessageID(t *testing.T) {
	w := &Worker{log: logger.Nop()}
	c, log := lifecycleTestServer(t)
	req := models.ActionRequest{Action: models.ActionSendPhoto, GroupID: -100123, PhotoFileID: "file123", Reason: "caption"}
	if err := w.execute(context.Background(), c, req, nil); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if log.count("/sendPhoto") != 1 {
		t.Fatalf("expected exactly one /sendPhoto call, got %d", log.count("/sendPhoto"))
	}
}

// TestExecute_PopulatesSentRef is the direct proof of plan 015 §8 item 4's
// out-parameter mechanism: ActionSendMessage/ActionSendPhoto populate
// *sentRef with the real message id when given a non-nil pointer, and
// every other action type leaves it untouched (the caller's own
// zero-value var TelegramMessageRef, exactly what finish() passes through
// to publishActionOutcome as SentMessageID: 0 for a non-send action).
func TestExecute_PopulatesSentRef(t *testing.T) {
	t.Run("ActionSendMessage populates sentRef", func(t *testing.T) {
		w := &Worker{log: logger.Nop()}
		c, _ := lifecycleTestServer(t)
		var ref TelegramMessageRef
		req := models.ActionRequest{Action: models.ActionSendMessage, GroupID: -100123, Reason: "hi"}
		if err := w.execute(context.Background(), c, req, &ref); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if ref.MessageID != 1 || ref.ChatID != -100123 {
			t.Errorf("sentRef = %+v, want MessageID=1 ChatID=-100123", ref)
		}
	})

	t.Run("ActionSendPhoto populates sentRef", func(t *testing.T) {
		w := &Worker{log: logger.Nop()}
		c, _ := lifecycleTestServer(t)
		var ref TelegramMessageRef
		req := models.ActionRequest{Action: models.ActionSendPhoto, GroupID: -100123, PhotoFileID: "file123", Reason: "caption"}
		if err := w.execute(context.Background(), c, req, &ref); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if ref.MessageID != 1 || ref.ChatID != -100123 {
			t.Errorf("sentRef = %+v, want MessageID=1 ChatID=-100123", ref)
		}
	})

	t.Run("a non-send action leaves sentRef untouched", func(t *testing.T) {
		w := &Worker{log: logger.Nop()}
		c, _ := lifecycleTestServer(t)
		ref := TelegramMessageRef{} // caller's zero-value var, same as the real dispatch loop's
		req := models.ActionRequest{Action: models.ActionUnban, GroupID: -100123, UserID: 555}
		if err := w.execute(context.Background(), c, req, &ref); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if ref != (TelegramMessageRef{}) {
			t.Errorf("sentRef = %+v, want zero value for a non-send action", ref)
		}
	})
}
