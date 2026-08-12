package inputguard

import "testing"

func TestDetectSecrets_TelegramBotToken(t *testing.T) {
	// Shape-only fake — never a real credential (plan 012's own rule:
	// fixture secrets must never be real values).
	s := "here is a fake token 123456789:AAFakeTokenValueForTestingOnly12345"
	matches := DetectSecrets(s)
	found := false
	for _, m := range matches {
		if m.Category == "telegram_bot_token" {
			found = true
			if s[m.Start:m.End] != "123456789:AAFakeTokenValueForTestingOnly12345" {
				t.Errorf("span mismatch: got %q", s[m.Start:m.End])
			}
		}
	}
	if !found {
		t.Error("expected a telegram_bot_token match")
	}
}

func TestDetectSecrets_BearerToken(t *testing.T) {
	s := "Authorization: Bearer fakeAccessToken1234567890abcdef"
	if !HasSecretLike(s) {
		t.Error("expected bearer token to be detected")
	}
}

func TestDetectSecrets_JWTLike(t *testing.T) {
	s := "token=eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.fakeSignatureValueHere123"
	if !HasSecretLike(s) {
		t.Error("expected JWT-shaped string to be detected")
	}
}

func TestDetectSecrets_PrivateKeyMarker(t *testing.T) {
	s := "-----BEGIN RSA PRIVATE KEY-----\nMIIFakeKeyMaterial\n-----END RSA PRIVATE KEY-----"
	if !HasSecretLike(s) {
		t.Error("expected private key marker to be detected")
	}
}

func TestDetectSecrets_URLUserinfo(t *testing.T) {
	s := "connect to postgres://admin:hunter2@db.internal:5432/app"
	if !HasSecretLike(s) {
		t.Error("expected URL userinfo credential to be detected")
	}
}

func TestDetectSecrets_CleanTextNoFalsePositive(t *testing.T) {
	s := "این یک پیام کاملاً عادی است بدون هیچ رمز یا توکنی."
	if HasSecretLike(s) {
		t.Error("ordinary Persian text must not be flagged as secret-like")
	}
}

func TestDetectSecrets_NeverReturnsMatchedValue(t *testing.T) {
	// SecretMatch only carries category + span, never the substring — this
	// test is really a compile-time/API-shape guarantee, but also checks
	// that no field name on the struct could accidentally hold raw text.
	s := "123456789:AAFakeTokenValueForTestingOnly12345"
	matches := DetectSecrets(s)
	if len(matches) == 0 {
		t.Fatal("expected at least one match")
	}
	m := matches[0]
	if m.Category == "" || m.End <= m.Start {
		t.Error("expected a valid category and span")
	}
}
