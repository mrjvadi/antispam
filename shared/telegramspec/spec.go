// Package telegramspec vendors small, hand-picked slices of the Telegram
// Bot API spec that this project's client code hardcodes assumptions
// about — not the whole spec (that would be hundreds of KB for a handful
// of fields this codebase actually touches). Plan 018 §Phase E's own
// framing: "پیام کهنه دیگر ساکت نمی‌ماند؛ به‌روز کردن اسپک vendored یک PR
// آگاهانه است" — a stale hardcoded payload no longer stays silent, and
// bumping the vendored spec is always a conscious, reviewed PR (enforced
// by spec_test.go's hash check against VERSION), never silent drift.
//
// This exists because of a real bug: action-worker's restrictUser sent a
// ChatPermissions field (can_send_media_messages) that Telegram removed in
// Bot API 6.5 — nobody noticed until a live test found muted users could
// still send media. A test comparing the hardcoded flag list against a
// spec of record would have caught it immediately; that's this package.
package telegramspec

import (
	_ "embed"
	"encoding/json"
)

//go:embed chatpermissions.json
var chatPermissionsJSON []byte

//go:embed VERSION
var versionFile []byte

type chatPermissionsSpec struct {
	Type    string   `json:"type"`
	Fields  []string `json:"fields"`
	Source  string   `json:"source"`
	Version string   `json:"bot_api_version"`
}

// ChatPermissionsFields returns the vendored, pinned list of ChatPermissions
// field names — compare this against any hardcoded field list in client
// code (see action-worker's telegramclient_test.go) rather than trusting
// the hardcoded list to stay correct forever.
func ChatPermissionsFields() []string {
	var spec chatPermissionsSpec
	if err := json.Unmarshal(chatPermissionsJSON, &spec); err != nil {
		// The embedded file is baked in at build time from a file in this
		// same package — a parse failure here is a broken commit, not a
		// runtime condition callers should need to handle.
		panic("telegramspec: chatpermissions.json failed to parse: " + err.Error())
	}
	return spec.Fields
}

// ChatPermissionsJSON returns the raw embedded bytes — spec_test.go hashes
// this against VERSION's recorded chatpermissions_sha256.
func ChatPermissionsJSON() []byte {
	return chatPermissionsJSON
}

// VersionFile returns the raw embedded VERSION file contents.
func VersionFile() []byte {
	return versionFile
}
