// text_catalog_test.go validates config/locale/fa.yaml and
// config/locale/en.yaml against config/schemas/locale-text.schema.json
// (2026-08-29: moved from settings/fa.json + settings/en.json, explicit
// user request "قوانین داخل config"). Mirrors this directory's other
// catalog_test.go files' loader/schema-validation tests.
package locale_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/validator"
	"gopkg.in/yaml.v3"
)

func loadText(t *testing.T, filename string) map[string]string {
	t.Helper()
	root := repoRoot(t)
	path := filepath.Join(root, "config", "locale", filename)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	v, err := validator.Compile(filepath.Join(root, "config", "schemas", "locale-text.schema.json"))
	if err != nil {
		t.Fatalf("compile locale-text.schema.json: %v", err)
	}

	var rawDoc map[string]any
	if err := yaml.Unmarshal(raw, &rawDoc); err != nil {
		t.Fatalf("%s: unmarshal raw: %v", path, err)
	}
	if err := v.Validate(rawDoc); err != nil {
		t.Errorf("%s: schema validation failed: %v", path, err)
	}

	var typed map[string]string
	if err := yaml.Unmarshal(raw, &typed); err != nil {
		t.Fatalf("%s: unmarshal typed: %v", path, err)
	}
	return typed
}

func TestFaYAML_ValidatesAgainstSchema(t *testing.T) {
	entries := loadText(t, "fa.yaml")
	if len(entries) == 0 {
		t.Fatal("config/locale/fa.yaml has no entries")
	}
}

func TestEnYAML_ValidatesAgainstSchema(t *testing.T) {
	entries := loadText(t, "en.yaml")
	if len(entries) == 0 {
		t.Fatal("config/locale/en.yaml has no entries")
	}
}

// TestFaAndEnYAML_HaveTheSameKeySet is this project's own long-standing
// invariant (see this package's sibling TestCatalog_LanguagesHaveMatchingKeys
// for the embedded-baseline version of the same check): every key in one
// language must also exist in the other, so a group configured for either
// language never falls through to a half-translated reply.
func TestFaAndEnYAML_HaveTheSameKeySet(t *testing.T) {
	fa := loadText(t, "fa.yaml")
	en := loadText(t, "en.yaml")
	for k := range fa {
		if _, ok := en[k]; !ok {
			t.Errorf("key %q is in fa.yaml but missing from en.yaml", k)
		}
	}
	for k := range en {
		if _, ok := fa[k]; !ok {
			t.Errorf("key %q is in en.yaml but missing from fa.yaml", k)
		}
	}
}
