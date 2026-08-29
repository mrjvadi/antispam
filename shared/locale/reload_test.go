package locale

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// resetCatalogForTest snapshots the current catalog and restores it after
// the test — Configure mutates package-level state shared by every test in
// this (and the external tests/unit/locale) package, so any test that
// calls it must leave things exactly as it found them.
func resetCatalogForTest(t *testing.T) {
	t.Helper()
	before := snapshotCatalog()
	t.Cleanup(func() { swapCatalog(before) })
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
	resetCatalogForTest(t)
	before := T(Fa, "cmd.panel_close")

	Configure(t.Context(), "", time.Hour, nil)

	if got := T(Fa, "cmd.panel_close"); got != before {
		t.Fatalf("Configure(\"\") changed the catalog: got %q, want unchanged %q", got, before)
	}
}

func TestConfigureOverridesExistingKeyOnly(t *testing.T) {
	resetCatalogForTest(t)
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "fa.json"), `{"cmd.panel_close":"OVERRIDDEN"}`)

	untouchedBefore := T(Fa, "cmd.panel_no_permission")

	Configure(t.Context(), dir, time.Hour, nil)

	if got := T(Fa, "cmd.panel_close"); got != "OVERRIDDEN" {
		t.Fatalf("overridden key = %q, want %q", got, "OVERRIDDEN")
	}
	if got := T(Fa, "cmd.panel_no_permission"); got != untouchedBefore {
		t.Fatalf("a key the override file never mentioned changed: got %q, want unchanged %q", got, untouchedBefore)
	}
}

func TestConfigureAutoDetectsExtraLanguage(t *testing.T) {
	resetCatalogForTest(t)
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "extra", "tr.json"), `{"cmd.panel_close":"Kapat"}`)

	Configure(t.Context(), dir, time.Hour, nil)

	if got := T(Lang("tr"), "cmd.panel_close"); got != "Kapat" {
		t.Fatalf("auto-detected language key = %q, want %q", got, "Kapat")
	}
	// A key the new language never defines still falls back to
	// DefaultLang, exactly like any other unrecognized-language lookup —
	// dropping a file must not create a half-broken language.
	if got := T(Lang("tr"), "cmd.panel_no_permission"); got != T(DefaultLang, "cmd.panel_no_permission") {
		t.Fatalf("undefined key in new language = %q, want fallback to default lang", got)
	}
}

func TestConfigureMissingDirDegradesGracefully(t *testing.T) {
	resetCatalogForTest(t)
	before := T(Fa, "cmd.panel_close")

	Configure(t.Context(), filepath.Join(t.TempDir(), "does-not-exist"), time.Hour, nil)

	if got := T(Fa, "cmd.panel_close"); got != before {
		t.Fatalf("a missing dir changed the catalog: got %q, want unchanged %q", got, before)
	}
}

func TestConfigureMalformedFileKeepsPreviousCatalog(t *testing.T) {
	resetCatalogForTest(t)
	before := T(Fa, "cmd.panel_close")
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "fa.json"), `{not valid json`)

	Configure(t.Context(), dir, time.Hour, nil)

	if got := T(Fa, "cmd.panel_close"); got != before {
		t.Fatalf("a malformed override file changed the catalog: got %q, want unchanged %q", got, before)
	}
}

func TestConfigureRevertsToDefaultWhenOverrideFileRemoved(t *testing.T) {
	resetCatalogForTest(t)
	dir := t.TempDir()
	overridePath := filepath.Join(dir, "fa.json")
	writeJSON(t, overridePath, `{"cmd.panel_close":"OVERRIDDEN"}`)

	original := T(Fa, "cmd.panel_close")
	Configure(t.Context(), dir, time.Hour, nil)
	if got := T(Fa, "cmd.panel_close"); got != "OVERRIDDEN" {
		t.Fatalf("override didn't apply: got %q", got)
	}

	// Removing the file and reloading must revert to the embedded default —
	// reloadOnce rebuilds from the embedded baseline every tick specifically
	// so a deleted override can't linger forever as a stale in-memory copy.
	if err := os.Remove(overridePath); err != nil {
		t.Fatal(err)
	}
	reloadOnce(dir, nil)

	if got := T(Fa, "cmd.panel_close"); got != original {
		t.Fatalf("after removing the override file, got %q, want reverted to embedded default %q", got, original)
	}
}

func TestConfigureReloadsOnTicker(t *testing.T) {
	resetCatalogForTest(t)
	dir := t.TempDir()
	// Intentionally empty at Configure-time — the override is written only
	// after the background loop has started, so a passing test proves the
	// ticker actually re-reads the directory rather than only loading once.

	Configure(t.Context(), dir, 30*time.Millisecond, nil)

	writeJSON(t, filepath.Join(dir, "fa.json"), `{"cmd.panel_close":"RELOADED"}`)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if T(Fa, "cmd.panel_close") == "RELOADED" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("override never appeared within 2s of the ticker firing every 30ms")
}

// TestBuildFromDir_LoadsTheRealShippedYAML proves BuildFromDir actually
// parses the real config/locale/{fa,en}.yaml (YAML syntax, not just the
// JSON-flow-syntax fixtures every other test in this file uses) — the one
// thing none of those synthetic fixtures can catch, since valid JSON
// happens to also be valid YAML flow syntax.
func TestBuildFromDir_LoadsTheRealShippedYAML(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.work")); statErr == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find repo root (go.work)")
		}
		dir = parent
	}

	catalog := BuildFromDir(filepath.Join(dir, "config", "locale"), nil)
	if _, ok := catalog[Fa]["cmd.panel_close"]; !ok {
		t.Fatal(`catalog[Fa]["cmd.panel_close"] missing — did not load the real config/locale/fa.yaml`)
	}
	if _, ok := catalog[En]["cmd.panel_close"]; !ok {
		t.Fatal(`catalog[En]["cmd.panel_close"] missing — did not load the real config/locale/en.yaml`)
	}
}

// TestBuildFromDir_OverrideStillAppliesAlongsideNonLanguageFiles is the
// regression this project actually hit live on the 2026-08-29 deploy:
// loadCatalogFS scans every file in the directory, and ANY single decode
// failure aborts the WHOLE scan (returns nil, err — discarding fa/en
// overrides it had already parsed too, not just skipping the bad file).
// enums.yaml was missing from isReservedLangDirFile, so its
// map[string]map[string][]string shape failed to decode as
// map[string]string and silently voided every fa.yaml/en.yaml override in
// the same directory — not a phantom "enums" language (that failure mode
// leaves no partial result behind at all), just every real override
// quietly not applying while logging one warning per reload tick. A
// same-value fixture (matching the embedded baseline) would pass this
// check by accident even with the bug present, so this uses a value the
// embedded baseline provably does not have.
func TestBuildFromDir_OverrideStillAppliesAlongsideNonLanguageFiles(t *testing.T) {
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "fa.yaml"), `{"cmd.panel_close":"OVERRIDDEN-ALONGSIDE-ENUMS"}`)
	// enums.yaml's real shape: enum.value -> lang -> [words]. A flat
	// map[string]string decode of this fails, which is exactly what must
	// not be allowed to void the fa.yaml override above.
	writeJSON(t, filepath.Join(dir, "enums.yaml"), `{"digit.0":{"en":["0"],"fa":["۰"]}}`)
	writeJSON(t, filepath.Join(dir, "emoji.yaml"), `{"lock":{"fallback":"🔒"}}`)
	writeJSON(t, filepath.Join(dir, "commands.yaml"), `{"ban":{"set":{"id":"ban","fa":["بزن"]}}}`)

	catalog := BuildFromDir(dir, nil)
	if got := catalog[Fa]["cmd.panel_close"]; got != "OVERRIDDEN-ALONGSIDE-ENUMS" {
		t.Fatalf(`catalog[Fa]["cmd.panel_close"] = %q, want the override — a sibling enums.yaml/emoji.yaml/commands.yaml must never void it`, got)
	}
	for _, phantom := range []Lang{"enums", "emoji", "commands"} {
		if _, ok := catalog[phantom]; ok {
			t.Errorf("BuildFromDir misread %s.yaml as a language", phantom)
		}
	}
}
