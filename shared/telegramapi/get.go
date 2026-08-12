// Package telegramapi is the shared GET-based Telegram Bot API primitive
// used by every service that makes simple, read-only Bot API calls
// (getMe, getChatMember, getChatAdministrators, getChat,
// getUserProfilePhotos, createChatInviteLink, revokeChatInviteLink, ...).
//
// Found via a whole-codebase duplication audit (2026-08-10, user: "کد های
// تکراری زیاد تو کد ها هست"): command-handler, events-manager, and
// gateway each independently reimplemented the identical
// build-URL/bounded-timeout-GET/decode-{ok,result,description}-envelope/
// check-ok shape — one file's own doc comment even said so explicitly
// ("same pattern as command-handler/telegram.go's lookups") without ever
// extracting it. This package is that one shared primitive; each
// service's own wrapper functions now call FetchJSON and keep only their
// call-specific typed Result shape and business logic.
//
// Deliberately does NOT cover action-worker's telegramclient.go: that
// client is POST/form-encoded (moderation actions carry inline keyboards,
// captions, and other payloads GET's query-string shape doesn't fit),
// already consolidated within its own single file, and paired with its
// own retry/error-classification machinery (ClassifyTelegramError) this
// package has no equivalent need for — unifying two structurally
// different HTTP shapes into one is a separate, larger, and much
// riskier change than this pass's actual duplication (three independent
// GET-based reimplementations), so it's a documented scope boundary, not
// an oversight.
package telegramapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/redact"
)

// DefaultTimeout matches every one of this package's three original
// call sites' own identical 8-second bound before extraction.
const DefaultTimeout = 8 * time.Second

// DefaultAPIBase returns the Telegram Bot API base URL, overridable via
// TELEGRAM_API_BASE for a self-hosted Bot API server — the same
// one-line function independently copy-pasted across command-handler,
// gateway, events-manager, and action-worker before this extraction
// (2026-08-10 duplication audit).
func DefaultAPIBase() string {
	return sharedcfg.Env("TELEGRAM_API_BASE", "https://api.telegram.org")
}

// FetchJSON performs a bounded-timeout GET against
// "<apiBase>/bot<token>/<method>?<query>" and decodes the Bot API's
// universal {ok, result, description} envelope, returning Result as raw
// JSON for the caller to unmarshal into whatever typed shape that
// specific method needs. Returns a formatted error — with token
// redaction applied to any transport-level error, matching every
// original call site's own existing convention — on a transport
// failure, a malformed envelope, or ok:false.
func FetchJSON(ctx context.Context, client *http.Client, apiBase, token, method string, query url.Values, timeout time.Duration) (json.RawMessage, error) {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	reqURL := fmt.Sprintf("%s/bot%s/%s", apiBase, token, method)
	if len(query) > 0 {
		reqURL += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, redact.Err(err, token)
	}
	defer resp.Body.Close()

	var envelope struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
	}
	// 64KiB matches action-worker's telegramclient.go's own bound for the
	// same kind of response; command-handler's original telegramGet used
	// a tighter 16KiB (every one of its own call sites' responses are far
	// smaller) — widened to 64KiB here since this is now shared by
	// getChatAdministrators too, whose response scales with group size.
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&envelope); err != nil {
		return nil, fmt.Errorf("decode telegram %s response: %w", method, err)
	}
	if !envelope.OK {
		return nil, fmt.Errorf("telegram %s: %s", method, envelope.Description)
	}
	return envelope.Result, nil
}
