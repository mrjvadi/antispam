// Package locale_test validates config/locale/enums.yaml against
// config/schemas/locale-enums.schema.json (2026-08-29: moved from
// settings/enums.json, explicit user request "قوانین داخل config").
// Mirrors tests/unit/locks and tests/unit/setupprofiles' own loader/
// schema-validation tests: the catalog is DATA ONLY (shared/enumwords'
// own loadCatalog does a plain YAML decode, not full JSON-Schema
// validation), so this test is the actual schema-conformance gate.
package locale_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/validator"
	"gopkg.in/yaml.v3"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.work")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find repo root (go.work) from " + dir)
		}
		dir = parent
	}
}

func loadEnums(t *testing.T) map[string]map[string][]string {
	t.Helper()
	root := repoRoot(t)
	path := filepath.Join(root, "config", "locale", "enums.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	v, err := validator.Compile(filepath.Join(root, "config", "schemas", "locale-enums.schema.json"))
	if err != nil {
		t.Fatalf("compile locale-enums.schema.json: %v", err)
	}

	var rawDoc map[string]any
	if err := yaml.Unmarshal(raw, &rawDoc); err != nil {
		t.Fatalf("%s: unmarshal raw: %v", path, err)
	}
	if err := v.Validate(rawDoc); err != nil {
		t.Errorf("%s: schema validation failed: %v", path, err)
	}

	var typed map[string]map[string][]string
	if err := yaml.Unmarshal(raw, &typed); err != nil {
		t.Fatalf("%s: unmarshal typed: %v", path, err)
	}
	return typed
}

func TestEnumsYAML_ValidatesAgainstSchema(t *testing.T) {
	entries := loadEnums(t)
	if len(entries) == 0 {
		t.Fatal("config/locale/enums.yaml has no entries")
	}
}

// TestEnumsYAML_EveryKeyHasEnglish pins the one hard requirement
// shared/enumwords itself relies on implicitly: English is always
// accepted regardless of a group's configured language (see settings/
// README.md's own note on this), so every enum value needs at least an
// "en" word list.
func TestEnumsYAML_EveryKeyHasEnglish(t *testing.T) {
	entries := loadEnums(t)
	for key, langs := range entries {
		if len(langs["en"]) == 0 {
			t.Errorf("%s: missing a non-empty \"en\" word list", key)
		}
	}
}

// TestEnumsYAML_NoDuplicateWordsWithinAKey catches a copy-paste mistake
// where the same word is registered twice for one enum/lang pair —
// harmless to Resolve, but a sign the file was edited carelessly.
func TestEnumsYAML_NoDuplicateWordsWithinAKey(t *testing.T) {
	entries := loadEnums(t)
	for key, langs := range entries {
		for lang, words := range langs {
			seen := map[string]bool{}
			for _, w := range words {
				if seen[w] {
					t.Errorf("%s.%s: duplicate word %q", key, lang, w)
				}
				seen[w] = true
			}
		}
	}
}
