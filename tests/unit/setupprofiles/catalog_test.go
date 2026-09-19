// Package setupprofiles_test validates every config/profiles/setup/*.yaml
// file against config/schemas/profile.schema.json (2026-08-29: moved from
// a single list file to one file per profile, "فایل بندی کن", each now
// carrying a complete groupsettings.Settings snapshot rather than 3
// hand-picked fields — "هر کدوم هم باید همه ای تنظیماتی که برای گروه
// میشه رو داخل این بیاره"). Mirrors tests/unit/locks' own loader/schema-
// validation test exactly, for the same reason: the catalog is DATA
// ONLY (services/command-handler/cmdhandler/setupprofiles.go's
// loadSetupProfiles does lightweight structural checks, not full
// JSON-Schema validation), so this test is the actual schema-conformance
// gate.
package setupprofiles_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/validator"
	"gopkg.in/yaml.v3"
)

type profileEntry struct {
	ID            string         `yaml:"id"`
	Default       bool           `yaml:"default"`
	LabelKey      string         `yaml:"label_key"`
	LocksBlockKey string         `yaml:"locks_block_key"`
	Settings      map[string]any `yaml:"settings"`
}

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

// loadCatalog reads every config/profiles/setup/*.yaml file, validating
// each against config/schemas/profile.schema.json, and returns the typed
// entries keyed by filename.
func loadCatalog(t *testing.T) map[string]profileEntry {
	t.Helper()
	root := repoRoot(t)
	dir := filepath.Join(root, "config", "profiles", "setup")
	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		t.Fatalf("glob %s: %v", dir, err)
	}
	if len(files) == 0 {
		t.Fatalf("%s has no *.yaml profile files", dir)
	}

	v, err := validator.Compile(filepath.Join(root, "config", "schemas", "profile.schema.json"))
	if err != nil {
		t.Fatalf("compile profile.schema.json: %v", err)
	}

	entries := make(map[string]profileEntry, len(files))
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}

		// Validate the whole document as a generic map[string]any (the
		// schema's own top-level type is "object", one profile per file)
		// before decoding into the typed struct above — a schema
		// violation must fail loudly here, not silently decode into a
		// zero-valued field, same discipline as tests/unit/locks' own
		// catalog_test.go.
		var rawDoc map[string]any
		if err := yaml.Unmarshal(raw, &rawDoc); err != nil {
			t.Fatalf("%s: unmarshal raw: %v", path, err)
		}
		if err := v.Validate(rawDoc); err != nil {
			t.Errorf("%s: schema validation failed: %v", path, err)
		}

		var e profileEntry
		if err := yaml.Unmarshal(raw, &e); err != nil {
			t.Fatalf("%s: unmarshal typed: %v", path, err)
		}
		entries[filepath.Base(path)] = e
	}
	return entries
}

func TestSetupProfilesYAML_ValidatesAgainstSchema(t *testing.T) {
	entries := loadCatalog(t)
	if len(entries) == 0 {
		t.Fatal("config/profiles/setup has no profile files")
	}
}

// TestSetupProfilesYAML_HasExactlyOneDefault pins the one structural
// requirement setupprofiles.go's own loadSetupProfiles enforces at
// runtime (fail-open to defaultSetupProfiles otherwise): exactly one
// profile across the whole directory must set default: true, since
// setupProfileFor falls back to it for "" (bare /setup) and any
// unrecognized category.
func TestSetupProfilesYAML_HasExactlyOneDefault(t *testing.T) {
	entries := loadCatalog(t)
	defaultCount := 0
	for _, e := range entries {
		if e.Default {
			defaultCount++
		}
	}
	if defaultCount != 1 {
		t.Fatalf("config/profiles/setup has %d profiles marked default: true, want exactly 1", defaultCount)
	}
}

// TestSetupProfilesYAML_NoDuplicateIDs proves no two files can silently
// claim the same id — loadSetupProfiles' map-building loop would just
// keep the last one loaded without ever noticing, same discipline as
// tests/unit/locks' own catalog_test.go.
func TestSetupProfilesYAML_NoDuplicateIDs(t *testing.T) {
	entries := loadCatalog(t)
	seen := map[string]string{} // id -> filename that first claimed it
	for filename, e := range entries {
		if other, dup := seen[e.ID]; dup {
			t.Errorf("duplicate profile id %q in %s and %s", e.ID, other, filename)
		}
		seen[e.ID] = filename
	}
}

// TestSetupProfilesYAML_LocaleKeysLookReal is a light sanity check (not a
// substitute for the locale package's own coverage tests): every
// label_key/locks_block_key must at least follow the expected prefix
// convention the schema pins, catching an obvious typo like
// "cmd.setup_preset_" -> "cmd.setup_presets_" at YAML-review time rather
// than only at runtime when locale.T falls back to the bare key string.
func TestSetupProfilesYAML_LocaleKeysLookReal(t *testing.T) {
	entries := loadCatalog(t)
	for filename, e := range entries {
		if e.LabelKey == "" {
			t.Errorf("%s: label_key must not be empty", filename)
		}
		if e.LocksBlockKey == "" {
			t.Errorf("%s: locks_block_key must not be empty", filename)
		}
	}
}

// TestSetupProfilesYAML_SettingsOmitsDerivedFields proves no profile
// accidentally hand-writes "policies" or "app_version" — both are
// deliberately excluded (system-managed/derived, see setupprofiles.go's
// own setupProfile.settings doc comment) and applySetupPreset overwrites
// them unconditionally, so a value written here would be silently
// discarded — better to catch that at review time than let it look load-
// bearing when it never is.
func TestSetupProfilesYAML_SettingsOmitsDerivedFields(t *testing.T) {
	entries := loadCatalog(t)
	for filename, e := range entries {
		for _, forbidden := range []string{"policies", "app_version"} {
			if _, present := e.Settings[forbidden]; present {
				t.Errorf("%s: settings.%s is derived/system-managed and must not be set here", filename, forbidden)
			}
		}
	}
}
