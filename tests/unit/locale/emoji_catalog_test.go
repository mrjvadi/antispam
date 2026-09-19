// emoji_catalog_test.go validates config/locale/emoji.yaml against
// config/schemas/locale-emoji.schema.json (2026-08-29: moved from
// settings/emoji.json, explicit user request "قوانین داخل config").
// Mirrors enums_catalog_test.go's own loader/schema-validation test.
package locale_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/validator"
	"gopkg.in/yaml.v3"
)

type emojiEntry struct {
	Fallback  string `yaml:"fallback"`
	PremiumID string `yaml:"premium_id"`
	Style     string `yaml:"style"`
}

func loadEmoji(t *testing.T) map[string]emojiEntry {
	t.Helper()
	root := repoRoot(t)
	path := filepath.Join(root, "config", "locale", "emoji.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	v, err := validator.Compile(filepath.Join(root, "config", "schemas", "locale-emoji.schema.json"))
	if err != nil {
		t.Fatalf("compile locale-emoji.schema.json: %v", err)
	}

	var rawDoc map[string]any
	if err := yaml.Unmarshal(raw, &rawDoc); err != nil {
		t.Fatalf("%s: unmarshal raw: %v", path, err)
	}
	if err := v.Validate(rawDoc); err != nil {
		t.Errorf("%s: schema validation failed: %v", path, err)
	}

	var typed map[string]emojiEntry
	if err := yaml.Unmarshal(raw, &typed); err != nil {
		t.Fatalf("%s: unmarshal typed: %v", path, err)
	}
	return typed
}

func TestEmojiYAML_ValidatesAgainstSchema(t *testing.T) {
	entries := loadEmoji(t)
	if len(entries) == 0 {
		t.Fatal("config/locale/emoji.yaml has no entries")
	}
}

// TestEmojiYAML_EveryEntryHasFallback pins the one hard requirement every
// reader depends on: PlainEmoji/Emoji() both need a real fallback string
// to ever be usable, premium_id/style are strictly optional extras.
func TestEmojiYAML_EveryEntryHasFallback(t *testing.T) {
	entries := loadEmoji(t)
	for name, e := range entries {
		if e.Fallback == "" {
			t.Errorf("%s: missing fallback", name)
		}
	}
}

// TestEmojiYAML_StyleIsAKnownButtonColor catches a typo'd style value
// that would otherwise silently render as Telegram's default button
// color instead of the intended one — Bot API 9.4 only accepts these
// three.
func TestEmojiYAML_StyleIsAKnownButtonColor(t *testing.T) {
	entries := loadEmoji(t)
	valid := map[string]bool{"": true, "primary": true, "success": true, "danger": true}
	for name, e := range entries {
		if !valid[e.Style] {
			t.Errorf("%s: unknown style %q", name, e.Style)
		}
	}
}
