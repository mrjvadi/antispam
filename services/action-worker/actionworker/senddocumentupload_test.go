package actionworker

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// senddocumentupload_test.go covers sendDocumentUpload (2026-08-29,
// /backup's "too large for a text message" follow-up) — the one client
// method in this file that sends multipart/form-data instead of the
// form-url-encoded body telegramClientTestServer's helper parses, so it
// needs its own small test server.

func TestSendDocumentUpload_SendsMultipartFileAndFields(t *testing.T) {
	var gotChatID, gotCaption, gotFilename string
	var gotContent []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			t.Fatalf("server: ParseMultipartForm: %v", err)
		}
		gotChatID = r.FormValue("chat_id")
		gotCaption = r.FormValue("caption")
		file, header, err := r.FormFile("document")
		if err != nil {
			t.Fatalf("server: FormFile: %v", err)
		}
		defer file.Close()
		gotFilename = header.Filename
		gotContent, _ = io.ReadAll(file)

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":777}}`))
	}))
	t.Cleanup(srv.Close)

	c := &telegramClient{
		token:      "test-token",
		apiBase:    srv.URL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
		log:        logger.Nop(),
	}

	content := []byte(`{"chat_id":-100123,"settings":{}}`)
	msgID, err := c.sendDocumentUpload(t.Context(), -100123, "backup_-100123_v7.json", content, "Current group settings")
	if err != nil {
		t.Fatalf("sendDocumentUpload: %v", err)
	}
	if msgID != 777 {
		t.Errorf("message id = %d, want 777", msgID)
	}
	if gotChatID != "-100123" {
		t.Errorf("chat_id field = %q, want -100123", gotChatID)
	}
	if gotCaption != "Current group settings" {
		t.Errorf("caption field = %q", gotCaption)
	}
	if gotFilename != "backup_-100123_v7.json" {
		t.Errorf("uploaded filename = %q", gotFilename)
	}
	if !bytes.Equal(gotContent, content) {
		t.Errorf("uploaded content = %q, want %q", gotContent, content)
	}
}

func TestSendDocumentUpload_NoCaptionOmitsCaptionField(t *testing.T) {
	var sawCaption bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			t.Fatalf("server: ParseMultipartForm: %v", err)
		}
		sawCaption = r.MultipartForm.Value["caption"] != nil
		if file, _, err := r.FormFile("document"); err == nil {
			file.Close()
		}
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
	if _, err := c.sendDocumentUpload(t.Context(), -100123, "f.json", []byte("{}"), ""); err != nil {
		t.Fatalf("sendDocumentUpload: %v", err)
	}
	if sawCaption {
		t.Error("empty caption must not send a caption field at all")
	}
}

func TestSendDocumentUpload_TelegramErrorPropagates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":false,"error_code":413,"description":"Request Entity Too Large"}`))
	}))
	t.Cleanup(srv.Close)

	c := &telegramClient{
		token:      "test-token",
		apiBase:    srv.URL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
		log:        logger.Nop(),
	}
	if _, err := c.sendDocumentUpload(t.Context(), -100123, "f.json", []byte("{}"), ""); err == nil {
		t.Fatal("expected an error for a non-ok Telegram response")
	}
}
