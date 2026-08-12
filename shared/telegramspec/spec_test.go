package telegramspec

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// TestChatPermissionsJSONMatchesPinnedHash is Phase E's "updating the
// vendored spec is a conscious PR" enforcement: if chatpermissions.json
// changes without VERSION's chatpermissions_sha256 line being updated to
// match, this fails — an edit can never silently drift the pinned spec.
func TestChatPermissionsJSONMatchesPinnedHash(t *testing.T) {
	pinned := ""
	for line := range strings.SplitSeq(string(VersionFile()), "\n") {
		line = strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(line, "chatpermissions_sha256="); ok {
			pinned = after
			break
		}
	}
	if pinned == "" {
		t.Fatal("VERSION file has no chatpermissions_sha256= line")
	}

	sum := sha256.Sum256(ChatPermissionsJSON())
	got := hex.EncodeToString(sum[:])
	if got != pinned {
		t.Fatalf("chatpermissions.json sha256 = %s, VERSION pins %s — "+
			"either chatpermissions.json was edited without updating VERSION, "+
			"or vice versa; both must change together in the same conscious PR", got, pinned)
	}
}

func TestChatPermissionsFields_NoDuplicatesOrBlanks(t *testing.T) {
	fields := ChatPermissionsFields()
	if len(fields) == 0 {
		t.Fatal("ChatPermissionsFields() returned no fields")
	}
	seen := map[string]bool{}
	for _, f := range fields {
		if strings.TrimSpace(f) == "" {
			t.Error("ChatPermissionsFields() contains a blank field name")
		}
		if seen[f] {
			t.Errorf("ChatPermissionsFields() contains duplicate field %q", f)
		}
		seen[f] = true
	}
}

func TestChatPermissionsJSON_IsNotEmpty(t *testing.T) {
	if len(bytes.TrimSpace(ChatPermissionsJSON())) == 0 {
		t.Fatal("embedded chatpermissions.json is empty")
	}
}
