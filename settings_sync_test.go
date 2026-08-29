package main

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestFaEmbeddedMatchesConfigSource, TestEnEmbeddedMatchesConfigSource,
// TestEnumsEmbeddedMatchesConfigSource, TestEmojiEmbeddedMatchesConfigSource,
// and TestCommandsEmbeddedMatchesConfigSource guard the rule settled
// 2026-08-12 and completed 2026-08-29: config/locale/*.yaml is the one
// place these 5 datasets get hand-edited (fully migrated off the original
// settings/*.json + LOCALE_LANG_DIR mechanism, explicit user request
// "قوانین داخل config" — see git log for that history, including plan 085
// for the original drift this guard was built to close: 129 locale keys,
// 1 emoji name, 17 commands, discovered stale).
//
// shared/locale/lang/*.json, shared/commands/triggers.json, and
// shared/enumwords/enums.json are NOT a second source of truth: they only
// exist because Go's //go:embed can't reach outside its own package
// directory — they are a mechanical mirror, produced by
// scripts/sync-embedded-locale.sh, never a second source of truth. If
// someone edits shared/ directly (or forgets to run the sync script after
// editing config/locale/), these tests fail immediately instead of the
// two silently drifting apart again. The comparison is semantic (decode
// both generically, deep-equal), not byte-exact, since the source is YAML
// and the embedded mirror stays JSON (no reason to touch every reader).
func TestFaEmbeddedMatchesConfigSource(t *testing.T) {
	assertYAMLSourceMatchesJSONEmbedded(t, "config/locale/fa.yaml", "shared/locale/lang/fa.json")
}

func TestEnEmbeddedMatchesConfigSource(t *testing.T) {
	assertYAMLSourceMatchesJSONEmbedded(t, "config/locale/en.yaml", "shared/locale/lang/en.json")
}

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
