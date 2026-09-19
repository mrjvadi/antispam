// commands_catalog_test.go validates config/locale/commands.yaml against
// config/schemas/locale-commands.schema.json (2026-08-29: moved from
// settings/commands.json, explicit user request "قوانین داخل config").
// Mirrors enums_catalog_test.go/emoji_catalog_test.go's own loader/
// schema-validation tests.
package locale_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/validator"
	"gopkg.in/yaml.v3"
)

type commandTriggerEntry struct {
	ID string   `yaml:"id"`
	En []string `yaml:"en"`
	Fa []string `yaml:"fa"`
}

func loadCommands(t *testing.T) map[string]map[string]commandTriggerEntry {
	t.Helper()
	root := repoRoot(t)
	path := filepath.Join(root, "config", "locale", "commands.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	v, err := validator.Compile(filepath.Join(root, "config", "schemas", "locale-commands.schema.json"))
	if err != nil {
		t.Fatalf("compile locale-commands.schema.json: %v", err)
	}

	var rawDoc map[string]any
	if err := yaml.Unmarshal(raw, &rawDoc); err != nil {
		t.Fatalf("%s: unmarshal raw: %v", path, err)
	}
	if err := v.Validate(rawDoc); err != nil {
		t.Errorf("%s: schema validation failed: %v", path, err)
	}

	var typed map[string]map[string]commandTriggerEntry
	if err := yaml.Unmarshal(raw, &typed); err != nil {
		t.Fatalf("%s: unmarshal typed: %v", path, err)
	}
	return typed
}

func TestCommandsYAML_ValidatesAgainstSchema(t *testing.T) {
	groups := loadCommands(t)
	if len(groups) == 0 {
		t.Fatal("config/locale/commands.yaml has no groups")
	}
}

// TestCommandsYAML_NoDuplicateIDs proves no two entries anywhere in the
// file (even across different groups) claim the same command id — the
// flattening step (flattenNestedTriggers) would silently let the last one
// loaded win, hiding a real authoring mistake.
func TestCommandsYAML_NoDuplicateIDs(t *testing.T) {
	groups := loadCommands(t)
	seen := map[string]string{} // id -> "group.action" that first claimed it
	for group, actions := range groups {
		for action, entry := range actions {
			if entry.ID == "" {
				t.Errorf("%s.%s: missing id", group, action)
				continue
			}
			key := group + "." + action
			if other, dup := seen[entry.ID]; dup {
				t.Errorf("duplicate command id %q in %s and %s", entry.ID, other, key)
			}
			seen[entry.ID] = key
		}
	}
}

// TestCommandsYAML_EveryEntryHasAtLeastOneTrigger catches an entry that
// somehow has neither "en" nor "fa" words — unreachable by any real user
// input, a sign of a copy-paste mistake while editing.
func TestCommandsYAML_EveryEntryHasAtLeastOneTrigger(t *testing.T) {
	groups := loadCommands(t)
	for group, actions := range groups {
		for action, entry := range actions {
			if len(entry.En) == 0 && len(entry.Fa) == 0 {
				t.Errorf("%s.%s (id=%q): no en or fa trigger words at all", group, action, entry.ID)
			}
		}
	}
}
