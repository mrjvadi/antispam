package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"

	"github.com/mrjvadi/antispamV2/shared/telegramapi"
)

// resolveBotIdentity calls Telegram's getMe to resolve a token's numeric bot
// id and username — used to upsert the bot registry before starting ingestion.
func resolveBotIdentity(ctx context.Context, token string) (id int64, username string, err error) {
	raw, err := telegramapi.FetchJSON(ctx, http.DefaultClient, telegramAPIBase(), token, "getMe", nil, 10*time.Second)
	if err != nil {
		return 0, "", err
	}

	var result struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return 0, "", err
	}
	return result.ID, result.Username, nil
}

// tokenHash returns sha256(token) hex-encoded — the plaintext token itself
// is never persisted to Postgres.
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
