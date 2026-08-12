package gateway

import (
	"encoding/hex"
	"net/http"
	"os"
	"testing"
)

// TestHardenedServer_HasNonZeroTimeouts guards plan 012 §12 Phase B item 2:
// both HTTP entry points this package exposes (gateway.go's own
// listenAndServe and botmanager.go's startHTTPServer, the actually-live
// multi-bot production path — see hardenedServer's own doc comment) must
// share the same non-zero header/idle/read/write timeouts, so a
// Slowloris-style slow client can never hold a connection open
// indefinitely.
func TestHardenedServer_HasNonZeroTimeouts(t *testing.T) {
	srv := hardenedServer(":8080", http.NewServeMux())
	if srv.ReadHeaderTimeout <= 0 {
		t.Error("ReadHeaderTimeout must be non-zero")
	}
	if srv.ReadTimeout <= 0 {
		t.Error("ReadTimeout must be non-zero")
	}
	if srv.WriteTimeout <= 0 {
		t.Error("WriteTimeout must be non-zero")
	}
	if srv.IdleTimeout <= 0 {
		t.Error("IdleTimeout must be non-zero")
	}
}

func TestLoadBotsFromEnvSkipsMissingTokensAndNormalizesMode(t *testing.T) {
	t.Setenv("BOT_LABELS", "main, webhook, missing, ,invalid-mode")
	t.Setenv("BOT_TOKEN_MAIN", "main-secret")
	t.Setenv("BOT_MODE_MAIN", "POLLING")
	t.Setenv("BOT_TOKEN_WEBHOOK", "webhook-secret")
	t.Setenv("BOT_MODE_WEBHOOK", "webhook")
	t.Setenv("BOT_MODE_INVALID-MODE", "not-a-mode")
	t.Setenv("BOT_TOKEN_INVALID-MODE", "invalid-secret")
	_ = os.Unsetenv("BOT_TOKEN_MISSING")

	bots := LoadBotsFromEnv()
	if len(bots) != 3 {
		t.Fatalf("got %d configured bots, want 3: %+v", len(bots), bots)
	}
	if bots[0] != (BotConfig{Label: "main", Token: "main-secret", Mode: "polling"}) {
		t.Fatalf("unexpected main bot: %+v", bots[0])
	}
	if bots[1] != (BotConfig{Label: "webhook", Token: "webhook-secret", Mode: "webhook"}) {
		t.Fatalf("unexpected webhook bot: %+v", bots[1])
	}
	if bots[2].Mode != "polling" {
		t.Fatalf("invalid mode should fall back to polling: %+v", bots[2])
	}
}

func TestValidateWebhookSecretRequirement(t *testing.T) {
	webhookBot := []BotConfig{{Label: "prod", Token: "t", Mode: "webhook"}}
	pollingBot := []BotConfig{{Label: "dev", Token: "t", Mode: "polling"}}
	mixed := []BotConfig{pollingBot[0], webhookBot[0]}

	cases := []struct {
		name          string
		bots          []BotConfig
		secretToken   string
		allowInsecure string
		wantErr       bool
	}{
		{"webhook bot, no secret, no override -> rejected", webhookBot, "", "", true},
		{"webhook bot, secret set -> allowed", webhookBot, "s3cr3t", "", false},
		{"webhook bot, no secret, explicit override -> allowed", webhookBot, "", "true", false},
		{"webhook bot, no secret, override not exactly 'true' -> rejected", webhookBot, "", "1", true},
		{"polling-only, no secret -> allowed (no HTTP route to protect)", pollingBot, "", "", false},
		{"mixed bots, no secret -> rejected (the webhook one is unprotected)", mixed, "", "", true},
		{"mixed bots, secret set -> allowed", mixed, "s3cr3t", "", false},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			err := validateWebhookSecretRequirement(tt.bots, tt.secretToken, tt.allowInsecure)
			if tt.wantErr && err == nil {
				t.Fatal("got nil error, want a startup-blocking error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("got unexpected error: %v", err)
			}
		})
	}
}

func TestTokenHashIsStableAndDoesNotEqualPlaintext(t *testing.T) {
	const token = "123456:ABC-secret"
	got := tokenHash(token)
	if got == token {
		t.Fatal("tokenHash returned plaintext")
	}
	if len(got) != hex.EncodedLen(32) {
		t.Fatalf("hash length = %d, want %d", len(got), hex.EncodedLen(32))
	}
	if got != tokenHash(token) {
		t.Fatal("tokenHash is not deterministic")
	}
	if got == tokenHash(token+"-different") {
		t.Fatal("different tokens produced the same hash")
	}
}
