package redisstore

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// keys.go implements plan 012 §12 Phase F item 1: a typed key-component
// sanitizer for the untrusted strings this store embeds directly into
// Redis keys via fmt.Sprintf — a Telegram username, a normalized raid
// "name base," or (per item 3) a future per-group custom trigger word.
// Redis technically accepts almost any byte sequence in a key, which is
// exactly the risk this closes: every key in this store shares one flat
// keyspace, so an unbounded or delimiter-containing component could cause
// unbounded key growth (a very long display name) or, in principle, an
// unintended collision with a differently-structured key elsewhere in this
// file if a component happened to contain this store's own ":" delimiter.

const maxKeyComponentLen = 64

// sanitizeKeyComponent bounds an untrusted string before it's embedded in
// a Redis key. A component that's already short and free of this store's
// key delimiter/control characters passes through unchanged — still
// readable in `redis-cli KEYS`/`SCAN` for debugging, which matters more
// here than it would for a value payload. A component that's too long or
// contains a delimiter is replaced by a short digest instead: two
// different long/delimiter-bearing values can never collide onto the same
// sanitized component, but nothing about the digest itself is meant to be
// secret (this is collision-avoidance, not the HMAC-keyed privacy digest
// shared/inputguard.Text.Fingerprint provides — a plain hash is fine here
// since Redis keys aren't exported/logged the way a fingerprint is).
func sanitizeKeyComponent(s string) string {
	if len(s) <= maxKeyComponentLen && !strings.ContainsAny(s, ":\x00\n\r") {
		return s
	}
	sum := sha256.Sum256([]byte(s))
	return "h:" + hex.EncodeToString(sum[:])[:16]
}
