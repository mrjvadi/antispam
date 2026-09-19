// Package locks_test is the loader/parity test config/schemas/lock.schema.json's
// own doc comment refers to (Phase 2, decision-engine completion): it
// confirms config/locks/*.yaml is valid against its schema and matches
// services/command-handler/cmdhandler/panel.go's real toggle tables
// exactly — no orphan in either direction. The catalog itself is DATA
// ONLY this phase (nothing in shared/commandengine or a running service
// loads it yet), so this test is currently the sole reader.
package locks_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/services/command-handler/cmdhandler"
	"github.com/mrjvadi/antispamV2/shared/commandengine/validator"
	"gopkg.in/yaml.v3"
)

type lockEntry struct {
	ID            string   `yaml:"id"`
	Category      string   `yaml:"category"`
	Enforcement   string   `yaml:"enforcement"`
	PolicyKey     string   `yaml:"policy_key"`
	SupportsMode  bool     `yaml:"supports_mode"`
	HelpKey       string   `yaml:"help_key"`
	Requires      []string `yaml:"requires"`
	Conflicts     []string `yaml:"conflicts"`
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

// loadCatalog reads every config/locks/*.yaml file, validating each entry
// against config/schemas/lock.schema.json along the way, and returns the
// combined list plus a map for quick id lookup.
func loadCatalog(t *testing.T) ([]lockEntry, map[string]lockEntry) {
	t.Helper()
	root := repoRoot(t)
	dir := filepath.Join(root, "config", "locks")
	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no YAML files found under %s", dir)
	}

	v, err := validator.Compile(filepath.Join(root, "config", "schemas", "lock.schema.json"))
	if err != nil {
		t.Fatalf("compile lock.schema.json: %v", err)
	}

	var all []lockEntry
	byID := map[string]lockEntry{}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		// Validate each raw document against the schema (as a generic
		// map, matching validator.Validate's own documented input shape)
		// before decoding into the typed struct above — a schema
		// violation must fail loudly here, not silently decode into a
		// zero-valued field.
		var rawDocs []map[string]any
		if err := yaml.Unmarshal(raw, &rawDocs); err != nil {
			t.Fatalf("%s: unmarshal raw: %v", path, err)
		}
		for i, doc := range rawDocs {
			if err := v.Validate(doc); err != nil {
				t.Errorf("%s entry %d (%v): schema validation failed: %v", path, i, doc["id"], err)
			}
		}

		var entries []lockEntry
		if err := yaml.Unmarshal(raw, &entries); err != nil {
			t.Fatalf("%s: unmarshal typed: %v", path, err)
		}
		for _, e := range entries {
			if _, dup := byID[e.ID]; dup {
				t.Errorf("duplicate lock id %q (seen again in %s)", e.ID, path)
			}
			byID[e.ID] = e
			all = append(all, e)
		}
	}
	return all, byID
}

func TestCatalog_EveryEntryValidatesAgainstSchema(t *testing.T) {
	// loadCatalog itself fails the test (via t.Errorf) on any schema
	// violation — this test's body just forces that loading to happen.
	entries, _ := loadCatalog(t)
	if len(entries) == 0 {
		t.Fatal("expected at least one lock entry")
	}
}

// TestCatalog_EveryEntryIsARealToggle is the first parity direction: a
// cataloged id that doesn't name a real /panel toggle is stale data —
// either the toggle was renamed/removed in panel.go and the catalog
// wasn't updated, or the catalog has a typo.
func TestCatalog_EveryEntryIsARealToggle(t *testing.T) {
	entries, _ := loadCatalog(t)
	for _, e := range entries {
		if _, ok := cmdhandler.ToggleExists(e.ID); !ok {
			t.Errorf("config/locks catalog has id %q, but no such /panel toggle exists", e.ID)
		}
	}
}

// TestCatalog_EveryRealLockToggleIsCataloged is the reverse direction: a
// real lock toggle (lockToggles/textLockToggles/serviceLockToggles) with
// no catalog entry at all is the exact kind of silent gap this catalog
// exists to prevent — e.g. a new lock added to panel.go and never
// reflected here.
func TestCatalog_EveryRealLockToggleIsCataloged(t *testing.T) {
	_, byID := loadCatalog(t)
	for _, key := range cmdhandler.AllLockToggleKeys() {
		if _, ok := byID[key]; !ok {
			t.Errorf("panel toggle %q has no config/locks catalog entry", key)
		}
	}
}

// TestCatalog_PolicyKeyMatchesLockmode cross-checks the catalog's own
// policy_key/supports_mode fields against cmdhandler's real
// toggleKeyToPolicyKey (via the exported PolicyKeyForToggle) — the same
// "two hand-maintained strings in two modules" drift risk
// tests/unit/rules/policykey_toggle_parity_test.go already guards for
// Rule Engine rules, extended here to cover the catalog data itself.
func TestCatalog_PolicyKeyMatchesLockmode(t *testing.T) {
	entries, _ := loadCatalog(t)
	for _, e := range entries {
		realKey, hasReal := cmdhandler.PolicyKeyForToggle(e.ID)

		if e.SupportsMode {
			if !hasReal {
				t.Errorf("%q: catalog says supports_mode=true, but toggleKeyToPolicyKey has no entry", e.ID)
				continue
			}
			if string(realKey) != e.PolicyKey {
				t.Errorf("%q: catalog policy_key=%q, but toggleKeyToPolicyKey has %q", e.ID, e.PolicyKey, realKey)
			}
		} else if hasReal {
			t.Errorf("%q: catalog says supports_mode=false, but toggleKeyToPolicyKey DOES have an entry (%q) — catalog is stale", e.ID, realKey)
		}
	}
}
