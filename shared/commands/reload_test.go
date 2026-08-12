package commands

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// resetIndexForTest saves and restores the package-level byTrigger/bySpec
// maps — Configure/rebuildIndex mutate shared state across every test in
// this package, same reasoning as shared/locale's resetCatalogForTest.
func resetIndexForTest(t *testing.T) {
	t.Helper()
	beforeByTrigger := byTrigger
	beforeBySpec := bySpec
	t.Cleanup(func() {
		byTrigger = beforeByTrigger
		bySpec = beforeBySpec
	})
}

func writeJSON(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestConfigureEmptyDirIsNoop(t *testing.T) {
	resetIndexForTest(t)
	Configure(t.Context(), "", time.Hour, nil)

	if _, ok := Resolve("ban"); !ok {
		t.Fatal("Configure(\"\") must leave the embedded baseline intact")
	}
}

func TestConfigureAddsNewWordForExistingCommand(t *testing.T) {
	resetIndexForTest(t)
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, triggersOverrideFile), `{"ban":{"fa":["بزن"]}}`)

	Configure(t.Context(), dir, time.Hour, nil)

	if id, ok := Resolve("بزن"); !ok || id != Ban {
		t.Fatalf("Resolve(\"بزن\") = (%q, %v), want (%q, true)", id, ok, Ban)
	}
	// The override only added a word, it must not remove the existing ones.
	if id, ok := Resolve("ban"); !ok || id != Ban {
		t.Fatalf("existing trigger \"ban\" broke after override: (%q, %v)", id, ok)
	}
}

func TestConfigureMissingDirDegradesGracefully(t *testing.T) {
	resetIndexForTest(t)
	Configure(t.Context(), filepath.Join(t.TempDir(), "does-not-exist"), time.Hour, nil)

	if _, ok := Resolve("ban"); !ok {
		t.Fatal("a missing override dir must not break the embedded baseline")
	}
}

func TestConfigureMalformedFileKeepsPreviousCatalog(t *testing.T) {
	resetIndexForTest(t)
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, triggersOverrideFile), `{not valid json`)

	Configure(t.Context(), dir, time.Hour, nil)

	if _, ok := Resolve("ban"); !ok {
		t.Fatal("a malformed override file must not break the embedded baseline")
	}
}

func TestConfigureRevertsWhenOverrideFileRemoved(t *testing.T) {
	resetIndexForTest(t)
	dir := t.TempDir()
	overridePath := filepath.Join(dir, triggersOverrideFile)
	writeJSON(t, overridePath, `{"ban":{"fa":["بزن"]}}`)

	Configure(t.Context(), dir, time.Hour, nil)
	if _, ok := Resolve("بزن"); !ok {
		t.Fatal("override didn't apply")
	}

	if err := os.Remove(overridePath); err != nil {
		t.Fatal(err)
	}
	reloadOnce(dir, nil)

	if _, ok := Resolve("بزن"); ok {
		t.Fatal("after removing the override file, the added word should stop resolving")
	}
	if id, ok := Resolve("ban"); !ok || id != Ban {
		t.Fatalf("embedded default should still resolve after revert: (%q, %v)", id, ok)
	}
}

// triggersOverrideFile is a reserved filename, same guarantee shared/locale
// gives emoji.json inside the same directory: it must never accidentally
// collide with anything else read from LOCALE_LANG_DIR.
func TestOverrideFilenameIsCommandsJSON(t *testing.T) {
	if triggersOverrideFile != "commands.json" {
		t.Fatalf("triggersOverrideFile = %q, want \"commands.json\" (documented in README/.env.example)", triggersOverrideFile)
	}
}
