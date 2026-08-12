// Package safeobs implements plan 012 §12 Phase D items 1-2: a safe
// field/error API for logs, traces, and audit metadata, and the target for
// migrating the confirmed raw-content leak paths documented in that plan's
// §5.4 (message-analyzer's dry-run reason, command-handler's raw args in
// three places, nsfw-scanner's username/reason in evidence detail,
// utility-market's byte-truncated reply preview).
//
// The problem this closes: shared/logger.String/Any/Error hand any value —
// including raw user-controlled message text, command args, usernames, or
// upstream provider responses — straight to slog with no sensitivity
// policy. JSON logging alone doesn't fix this; the same raw content still
// ends up in whatever log aggregator, OTel exporter, or audit table the
// service is configured to send it to. shared/redact solves a narrower,
// different problem (stripping one specific known secret value, e.g. a bot
// token, out of an error message) — safeobs solves the general case: don't
// log the content at all, log a bounded, non-reversible summary instead.
package safeobs

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"unicode/utf8"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// digestKey is a fixed, non-secret HMAC key baked into the binary — not
// meant to be cryptographically hidden, only to stop a bare SHA-256 from
// being trivially rainbow-tabled for short, common strings (same reasoning
// as shared/inputguard.Text.Fingerprint).
var digestKey = []byte("antispamV2-safeobs-v1")

// digest returns a short, deterministic, non-reversible correlation token
// for value: two log lines with the same digest are very likely the same
// underlying value, but the digest alone can never reconstruct it.
func digest(value string) string {
	if value == "" {
		return ""
	}
	mac := hmac.New(sha256.New, digestKey)
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))[:12]
}

// SafeString replaces a raw, potentially user-controlled string with
// "len=<rune count> digest=<correlation token>" — never the content
// itself. Use this in place of logger.String(key, someUserControlledText)
// anywhere the value could be message text, command args, a username, a
// reason string, or an upstream provider response.
func SafeString(key, value string) logger.Field {
	return logger.String(key, fmt.Sprintf("len=%d digest=%s", utf8.RuneCountInString(value), digest(value)))
}

// SafePreview is for the one legitimate case where an admin-facing log
// line wants a short, human-readable hint of the content (e.g. "what did
// this reply preview look like") without the full value — a rune-safe
// truncation (never splitting a multi-byte UTF-8 character, unlike a
// byte-based truncate) to maxRunes, plus the same correlation digest so a
// truncated preview can still be matched across log lines.
func SafePreview(key, value string, maxRunes int) logger.Field {
	runes := []rune(value)
	preview := value
	truncated := false
	if len(runes) > maxRunes {
		preview = string(runes[:maxRunes])
		truncated = true
	}
	suffix := ""
	if truncated {
		suffix = "…"
	}
	return logger.String(key, fmt.Sprintf("%s%s (digest=%s)", preview, suffix, digest(value)))
}

// SafeCode is for values drawn from a small, known, non-sensitive enum
// (an error classification, a violation type, a fixed reason code) — pass
// through unchanged, since these were never raw user content to begin
// with. Exists mainly so a call site reads as an explicit, reviewed
// decision ("this field is safe as-is") rather than an oversight.
func SafeCode(key, code string) logger.Field {
	return logger.String(key, code)
}
