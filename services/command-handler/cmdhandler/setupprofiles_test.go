package cmdhandler

import (
	"os"
	"path/filepath"
	"testing"
)

// setupprofiles_test.go covers loadSetupProfiles (2026-08-29, "بیرون از
// کد باشه داخل ی yaml", then "فایل بندی کن" + "همه‌ی تنظیماتی که برای
// گروه میشه") — the fail-open contract (a missing/broken
// config/profiles/setup/*.yaml catalog must never break /setup), the
// one-file-per-profile layout, and the data-driven default profile.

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
	if err := loadSetupProfiles(root + "/config"); err != nil {
		t.Fatalf("loadSetupProfiles(real config dir): %v", err)
	}
	t.Cleanup(func() {
		setupProfiles = defaultSetupProfiles
		setupDefaultProfileID = "chat"
	})

	for _, category := range []string{"chat", "programming", "ai", "education", "gaming"} {
		if _, ok := setupProfiles[category]; !ok {
			t.Errorf("real config/profiles/setup has no %q entry", category)
		}
	}
	if setupDefaultProfileID != "chat" {
		t.Errorf(`setupDefaultProfileID = %q, want "chat"`, setupDefaultProfileID)
	}
}

func TestLoadSetupProfiles_MissingDirFailsOpen(t *testing.T) {
	setupProfiles = defaultSetupProfiles
	setupDefaultProfileID = "chat"
	t.Cleanup(func() {
		setupProfiles = defaultSetupProfiles
		setupDefaultProfileID = "chat"
	})

	err := loadSetupProfiles(t.TempDir())
	if err == nil {
		t.Fatal("expected an error for a config dir with no profiles/setup directory at all")
	}
	// Fail-open: setupProfiles must be left exactly as it was (the
	// built-in default), not cleared or partially populated.
	if _, ok := setupProfiles["chat"]; !ok {
		t.Error(`setupProfiles["chat"] missing after a failed load — fail-open contract broken`)
	}
}

func TestLoadSetupProfiles_NoDefaultIsRejected(t *testing.T) {
	setupProfiles = defaultSetupProfiles
	setupDefaultProfileID = "chat"
	t.Cleanup(func() {
		setupProfiles = defaultSetupProfiles
		setupDefaultProfileID = "chat"
	})

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "profiles", "setup"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A syntactically valid catalog that just never marks a profile
	// default: true — setupProfileFor's own "" and unrecognized-category
	// fallback would silently break without one.
	yamlContent := `
id: programming
label_key: cmd.setup_preset_programming
locks_block_key: cmd.setup_locks_block_dev
settings:
  block_forwarded: true
`
	if err := os.WriteFile(filepath.Join(dir, "profiles", "setup", "programming.yaml"), []byte(yamlContent), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := loadSetupProfiles(dir); err == nil {
		t.Fatal("expected an error for a catalog with no default: true profile")
	}
	if _, ok := setupProfiles["chat"]; !ok {
		t.Error(`setupProfiles["chat"] missing after a rejected load — fail-open contract broken`)
	}
}

func TestLoadSetupProfiles_TwoDefaultsIsRejected(t *testing.T) {
	setupProfiles = defaultSetupProfiles
	setupDefaultProfileID = "chat"
	t.Cleanup(func() {
		setupProfiles = defaultSetupProfiles
		setupDefaultProfileID = "chat"
	})

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "profiles", "setup"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"chat.yaml":   "id: chat\ndefault: true\nlabel_key: cmd.setup_preset_chat\nlocks_block_key: cmd.setup_locks_block\nsettings:\n  block_forwarded: true\n",
		"gaming.yaml": "id: gaming\ndefault: true\nlabel_key: cmd.setup_preset_gaming\nlocks_block_key: cmd.setup_locks_block_gaming\nsettings:\n  block_forwarded: true\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, "profiles", "setup", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := loadSetupProfiles(dir); err == nil {
		t.Fatal("expected an error for a catalog with two default: true profiles")
	}
	if _, ok := setupProfiles["chat"]; !ok {
		t.Error(`setupProfiles["chat"] missing after a rejected load — fail-open contract broken`)
	}
}

func TestLoadSetupProfiles_ValidFilesReplaceTheTable(t *testing.T) {
	setupProfiles = defaultSetupProfiles
	setupDefaultProfileID = "chat"
	t.Cleanup(func() {
		setupProfiles = defaultSetupProfiles
		setupDefaultProfileID = "chat"
	})

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "profiles", "setup"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"chat.yaml": `
id: chat
default: true
label_key: cmd.setup_preset_chat
locks_block_key: cmd.setup_locks_block
settings:
  block_forwarded: true
  block_files: true
  max_links_allowed: 0
`,
		"custom.yaml": `
id: custom
label_key: cmd.setup_preset_custom
locks_block_key: cmd.setup_locks_block_custom
settings:
  block_forwarded: false
`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, "profiles", "setup", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := loadSetupProfiles(dir); err != nil {
		t.Fatalf("loadSetupProfiles: %v", err)
	}
	if setupDefaultProfileID != "chat" {
		t.Errorf(`setupDefaultProfileID = %q, want "chat"`, setupDefaultProfileID)
	}
	custom, ok := setupProfiles["custom"]
	if !ok {
		t.Fatal(`expected a "custom" entry after loading — the whole point of moving this to YAML`)
	}
	if custom.labelKey != "cmd.setup_preset_custom" || custom.locksBlockKey != "cmd.setup_locks_block_custom" {
		t.Errorf("custom profile = %+v, fields did not round-trip from YAML", custom)
	}
	if custom.settings.BlockForwarded {
		t.Error("custom profile's settings.block_forwarded should have decoded to false")
	}
	chat := setupProfiles["chat"]
	if !chat.settings.BlockFiles || chat.settings.MaxLinksAllowed == nil || *chat.settings.MaxLinksAllowed != 0 {
		t.Errorf("chat profile settings did not round-trip: %+v", chat.settings)
	}
}
