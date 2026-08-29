package actionworker

import (
	"encoding/json"
	"testing"
)

// sendrichmessage_test.go covers sendRichMessageResult (2026-08-29, Bot
// API 10.1 Rich Messages — confirmed live against this project's own
// self-hosted Bot API server before building on it). Uses the shared
// form-url-encoded telegramClientTestServer helper (unlike
// sendDocumentUpload's own multipart-aware server): sendRichMessage's
// rich_message parameter travels as a JSON-encoded string field, the
// same form-post shape every other send* method in this file already
// uses.

func TestSendRichMessageResult_SendsHTMLAsJSONField(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	if _, err := c.sendRichMessageResult(t.Context(), -100123, "<table bordered><tr><th>a</th></tr></table>", ""); err != nil {
		t.Fatalf("sendRichMessageResult: %v", err)
	}

	var got map[string]string
	if err := json.Unmarshal([]byte(captured.Get("rich_message")), &got); err != nil {
		t.Fatalf("rich_message is not valid JSON: %v", err)
	}
	if got["html"] != "<table bordered><tr><th>a</th></tr></table>" {
		t.Errorf("rich_message.html = %q, want the real table markup", got["html"])
	}
}

func TestSendRichMessageResult_ReplyMarkupOptional(t *testing.T) {
	c, captured := telegramClientTestServer(t)

	if _, err := c.sendRichMessageResult(t.Context(), -100123, "<b>hi</b>", ""); err != nil {
		t.Fatalf("sendRichMessageResult: %v", err)
	}
	if captured.Has("reply_markup") {
		t.Error("empty replyMarkup must not send a reply_markup field at all")
	}

	if _, err := c.sendRichMessageResult(t.Context(), -100123, "<b>hi</b>", `{"inline_keyboard":[[]]}`); err != nil {
		t.Fatalf("sendRichMessageResult: %v", err)
	}
	if captured.Get("reply_markup") != `{"inline_keyboard":[[]]}` {
		t.Errorf("reply_markup = %q, want the passed markup", captured.Get("reply_markup"))
	}
}
