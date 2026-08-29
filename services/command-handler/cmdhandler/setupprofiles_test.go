package cmdhandler

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// setupprofiles_test.go covers loadSetupProfiles (2026-08-29, "بیرون از
// کد باشه داخل ی yaml") — both the fail-open contract (a missing/broken
// config/profiles/setup.yaml must never break /setup) and, via a real
// repo-relative path, that the actual shipped YAML loads correctly.

// repoRootFromCmdhandler walks up from this package's own directory to
// find go.work — mirrors tests/unit/locks' own repoRoot helper, needed
// here too since this package (unlike tests/) has no single fixed
// distance to the repo root worth hardcoding.
func repoRootFromCmdhandler(t *testing.T) string {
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

func TestLoadSetupProfiles_LoadsTheRealShippedYAML(t *testing.T) {
	root := repoRootFromCmdhandler(t)
	if err := loadSetupProfiles(root+"/config", logger.Nop()); err != nil {
		t.Fatalf("loadSetupProfiles(real config dir): %v", err)
	}
	t.Cleanup(func() { setupProfiles = defaultSetupProfiles })

	for _, category := range []string{"chat", "programming", "ai", "education", "gaming"} {
		if _, ok := setupProfiles[category]; !ok {
			t.Errorf("real config/profiles/setup.yaml has no %q entry", category)
		}
	}
}

func TestLoadSetupProfiles_MissingFileFailsOpen(t *testing.T) {
	setupProfiles = defaultSetupProfiles
	t.Cleanup(func() { setupProfiles = defaultSetupProfiles })

	err := loadSetupProfiles(t.TempDir(), logger.Nop())
	if err == nil {
		t.Fatal("expected an error for a config dir with no profiles/setup.yaml at all")
	}
	// Fail-open: setupProfiles must be left exactly as it was (the
	// built-in default), not cleared or partially populated.
	if _, ok := setupProfiles["chat"]; !ok {
		t.Error(`setupProfiles["chat"] missing after a failed load — fail-open contract broken`)
	}
}

func TestLoadSetupProfiles_MissingChatEntryIsRejected(t *testing.T) {
	setupProfiles = defaultSetupProfiles
	t.Cleanup(func() { setupProfiles = defaultSetupProfiles })

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "profiles"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A syntactically valid catalog that just never defines "chat" —
	// setupProfileFor's own "" and unrecognized-category fallback would
	// silently break without it.
	yamlContent := `
- id: programming
  forward_locked: true
  links_locked: false
  files_locked: false
  label_key: cmd.setup_preset_programming
  locks_block_key: cmd.setup_locks_block_dev
`
	if err := os.WriteFile(filepath.Join(dir, "profiles", "setup.yaml"), []byte(yamlContent), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := loadSetupProfiles(dir, logger.Nop()); err == nil {
		t.Fatal(`expected an error for a catalog with no "chat" entry`)
	}
	if _, ok := setupProfiles["chat"]; !ok {
		t.Error(`setupProfiles["chat"] missing after a rejected load — fail-open contract broken`)
	}
}

func TestLoadSetupProfiles_ValidFileReplacesTheTable(t *testing.T) {
	setupProfiles = defaultSetupProfiles
	t.Cleanup(func() { setupProfiles = defaultSetupProfiles })

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "profiles"), 0o755); err != nil {
		t.Fatal(err)
	}
	yamlContent := `
- id: chat
  forward_locked: true
  links_locked: true
  files_locked: true
  label_key: cmd.setup_preset_chat
  locks_block_key: cmd.setup_locks_block
- id: custom
  forward_locked: false
  links_locked: false
  files_locked: false
  label_key: cmd.setup_preset_custom
  locks_block_key: cmd.setup_locks_block_custom
`
	if err := os.WriteFile(filepath.Join(dir, "profiles", "setup.yaml"), []byte(yamlContent), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := loadSetupProfiles(dir, logger.Nop()); err != nil {
		t.Fatalf("loadSetupProfiles: %v", err)
	}
	custom, ok := setupProfiles["custom"]
	if !ok {
		t.Fatal(`expected a "custom" entry after loading — the whole point of moving this to YAML`)
	}
	if custom.labelKey != "cmd.setup_preset_custom" || custom.locksBlockKey != "cmd.setup_locks_block_custom" {
		t.Errorf("custom profile = %+v, fields did not round-trip from YAML", custom)
	}
}
