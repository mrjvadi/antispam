package main

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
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

// TestEnumsEmbeddedMatchesConfigSource is enums.json's own version of the
// check above — moved 2026-08-29 from settings/enums.json into
// config/locale/enums.yaml (explicit user request "قوانین داخل config"),
// so the mirror comparison is semantic (decode both, deep-equal), not
// byte-exact: the source is now YAML, the embedded mirror stays JSON (see
// scripts/sync-embedded-locale.sh's own note on why that format didn't
// need to change).
func TestEnumsEmbeddedMatchesConfigSource(t *testing.T) {
	src, err := os.ReadFile("config/locale/enums.yaml")
	if err != nil {
		t.Fatalf("reading config/locale/enums.yaml: %v", err)
	}
	var sourceDoc map[string]map[string][]string
	if err := yaml.Unmarshal(src, &sourceDoc); err != nil {
		t.Fatalf("parsing config/locale/enums.yaml: %v", err)
	}

	emb, err := os.ReadFile("shared/enumwords/enums.json")
	if err != nil {
		t.Fatalf("reading shared/enumwords/enums.json: %v", err)
	}
	var embeddedDoc map[string]map[string][]string
	if err := json.Unmarshal(emb, &embeddedDoc); err != nil {
		t.Fatalf("parsing shared/enumwords/enums.json: %v", err)
	}

	if !reflect.DeepEqual(sourceDoc, embeddedDoc) {
		t.Error("shared/enumwords/enums.json has drifted from config/locale/enums.yaml — edit the YAML, then run scripts/sync-embedded-locale.sh")
	}
}
