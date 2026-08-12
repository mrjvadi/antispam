package telegramui

import "testing"

func TestNewSafePlainText(t *testing.T) {
	if _, err := NewSafePlainText(""); err == nil {
		t.Error("expected an error for empty text")
	}
	if _, err := NewSafePlainText("hello"); err != nil {
		t.Errorf("unexpected error for valid text: %v", err)
	}
}

func TestNewSafeURL(t *testing.T) {
	valid := []string{"https://example.com", "http://example.com", "tg://resolve?domain=x"}
	for _, s := range valid {
		if _, err := NewSafeURL(s); err != nil {
			t.Errorf("NewSafeURL(%q) unexpected error: %v", s, err)
		}
	}
	invalid := []string{"javascript:alert(1)", "ftp://example.com", "not a url at all: %%%"}
	for _, s := range invalid {
		if _, err := NewSafeURL(s); err == nil {
			t.Errorf("NewSafeURL(%q) expected an error, got none", s)
		}
	}
}

func TestNewSafeUsername(t *testing.T) {
	valid := []string{"admin_user", "Test123", "abcde"}
	for _, s := range valid {
		if _, err := NewSafeUsername(s); err != nil {
			t.Errorf("NewSafeUsername(%q) unexpected error: %v", s, err)
		}
	}
	invalid := []string{"ab", "1abc", "has space", "way-too-long-a-username-for-telegram-to-ever-accept-this-one"}
	for _, s := range invalid {
		if _, err := NewSafeUsername(s); err == nil {
			t.Errorf("NewSafeUsername(%q) expected an error, got none", s)
		}
	}
}

func TestNewCallbackRef(t *testing.T) {
	if _, err := NewCallbackRef("pnl:home"); err != nil {
		t.Errorf("unexpected error for a short callback: %v", err)
	}
	tooLong := make([]byte, 65)
	for i := range tooLong {
		tooLong[i] = 'a'
	}
	if _, err := NewCallbackRef(string(tooLong)); err == nil {
		t.Error("expected an error for a 65-byte callback_data")
	}
}

func TestNewSafeCopyText(t *testing.T) {
	if _, err := NewSafeCopyText(""); err == nil {
		t.Error("expected an error for empty copy text")
	}
	if _, err := NewSafeCopyText("some code"); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestNewSafeCode(t *testing.T) {
	if _, err := NewSafeCode(""); err == nil {
		t.Error("expected an error for empty code text")
	}
	if _, err := NewSafeCode("x = 1"); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}
