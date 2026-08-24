package main

import (
	"bytes"
	"os"
	"testing"
)

// TestEmbeddedFilesMatchSettingsSource guards the rule settled 2026-08-12:
// settings/*.json is the one place these 4 files get hand-edited (see
// settings/README.md). shared/locale/lang/*.json and
// shared/commands/triggers.json exist only because Go's //go:embed can't
// reach outside its own package directory — they are a mechanical mirror,
// produced by scripts/sync-embedded-locale.sh, never a second source of
// truth. If someone edits shared/ directly (or forgets to run the sync
// script after editing settings/), this test fails immediately instead of
// the two silently drifting apart again — see plan 085 for the drift this
// closes (129 locale keys, 1 emoji name, 17 commands, discovered stale).
func TestEmbeddedFilesMatchSettingsSource(t *testing.T) {
	pairs := []struct {
		source   string
		embedded string
	}{
		{"settings/fa.json", "shared/locale/lang/fa.json"},
		{"settings/en.json", "shared/locale/lang/en.json"},
		{"settings/emoji.json", "shared/locale/lang/emoji.json"},
		{"settings/commands.json", "shared/commands/triggers.json"},
		{"settings/enums.json", "shared/enumwords/enums.json"},
	}

	for _, p := range pairs {
		src, err := os.ReadFile(p.source)
		if err != nil {
			t.Fatalf("reading %s: %v", p.source, err)
		}
		emb, err := os.ReadFile(p.embedded)
		if err != nil {
			t.Fatalf("reading %s: %v", p.embedded, err)
		}
		if !bytes.Equal(src, emb) {
			t.Errorf("%s has drifted from %s — edit %s, then run scripts/sync-embedded-locale.sh", p.embedded, p.source, p.source)
		}
	}
}
