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
// settings/*.json is the one place these 2 files get hand-edited (see
// settings/README.md — emoji.json/enums.json/commands.json all moved out
// to config/locale/*.yaml on 2026-08-29, see the tests below).
// shared/locale/lang/*.json exists only because Go's //go:embed can't
// reach outside its own package directory — it is a mechanical mirror,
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

// TestEnumsEmbeddedMatchesConfigSource, TestEmojiEmbeddedMatchesConfigSource,
// and TestCommandsEmbeddedMatchesConfigSource are enums.json/emoji.json/
// commands.json's own version of the check above — all three moved
// 2026-08-29 from settings/*.json into config/locale/*.yaml (explicit
// user request "قوانین داخل config"), so the mirror comparison is
// semantic (decode both generically, deep-equal), not byte-exact: the
// source is now YAML, the embedded mirror stays JSON (see
// scripts/sync-embedded-locale.sh's own note on why that format didn't
// need to change).
func TestEnumsEmbeddedMatchesConfigSource(t *testing.T) {
	assertYAMLSourceMatchesJSONEmbedded(t, "config/locale/enums.yaml", "shared/enumwords/enums.json")
}

func TestEmojiEmbeddedMatchesConfigSource(t *testing.T) {
	assertYAMLSourceMatchesJSONEmbedded(t, "config/locale/emoji.yaml", "shared/locale/lang/emoji.json")
}

func TestCommandsEmbeddedMatchesConfigSource(t *testing.T) {
	assertYAMLSourceMatchesJSONEmbedded(t, "config/locale/commands.yaml", "shared/commands/triggers.json")
}

func assertYAMLSourceMatchesJSONEmbedded(t *testing.T, sourcePath, embeddedPath string) {
	t.Helper()
	src, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatalf("reading %s: %v", sourcePath, err)
	}
	var sourceDoc map[string]any
	if err := yaml.Unmarshal(src, &sourceDoc); err != nil {
		t.Fatalf("parsing %s: %v", sourcePath, err)
	}

	emb, err := os.ReadFile(embeddedPath)
	if err != nil {
		t.Fatalf("reading %s: %v", embeddedPath, err)
	}
	var embeddedDoc map[string]any
	if err := json.Unmarshal(emb, &embeddedDoc); err != nil {
		t.Fatalf("parsing %s: %v", embeddedPath, err)
	}

	if !reflect.DeepEqual(sourceDoc, embeddedDoc) {
		t.Errorf("%s has drifted from %s — edit the YAML, then run scripts/sync-embedded-locale.sh", embeddedPath, sourcePath)
	}
}
