package commands

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// resetIndexForTest saves and restores the immutable live index — Configure/
// rebuildIndex replace it across tests, same reasoning as shared/locale's
// resetCatalogForTest.
func resetIndexForTest(t *testing.T) {
	t.Helper()
	before := liveIndex.Load()
	t.Cleanup(func() {
		liveIndex.Store(before)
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

// TestBuildTriggersFromDir_LoadsTheRealShippedYAML proves BuildTriggersFromDir
// actually parses the real config/locale/commands.yaml (YAML syntax, not
// just the JSON-flow-syntax fixtures every other test in this file uses)
// — the one thing none of those synthetic fixtures can catch, since valid
// JSON happens to also be valid YAML flow syntax.
func TestBuildTriggersFromDir_LoadsTheRealShippedYAML(t *testing.T) {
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

	triggers := BuildTriggersFromDir(filepath.Join(dir, "config", "locale"), nil)
	words, ok := triggers["ban"]
	if !ok || len(words["fa"]) == 0 {
		t.Fatalf(`triggers["ban"] = %+v, ok=%v, want a non-empty "fa" word list`, words, ok)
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
	writeJSON(t, filepath.Join(dir, triggersOverrideFile), `{"ban":{"set":{"id":"ban","fa":["بزن"]}}}`)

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
	writeJSON(t, overridePath, `{"ban":{"set":{"id":"ban","fa":["بزن"]}}}`)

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

// triggersOverrideFile names config/locale/commands.yaml (2026-08-29:
// moved from settings/commands.json, "قوانین داخل config").
func TestOverrideFilenameIsCommandsYAML(t *testing.T) {
	if triggersOverrideFile != "commands.yaml" {
		t.Fatalf("triggersOverrideFile = %q, want \"commands.yaml\"", triggersOverrideFile)
	}
}

func TestResolveNormalizesEverydayPersianTyping(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want ID
	}{
		{name: "zwnj", raw: "پاک‌کردن‌اخطارها", want: ClearWarns},
		{name: "zwnj inside compound", raw: "غیر‌فعال", want: DisableCommand},
		{name: "joined phrase", raw: "پاککردناخطارها", want: ClearWarns},
		{name: "Arabic letter forms", raw: "تنظيم قوانين", want: SetRules},
		{name: "extra Unicode whitespace", raw: "  آب\u00a0  و\tهوا  ", want: Weather},
		{name: "alef with madda", raw: "امار لینک", want: LinkStats},
		{name: "harakat", raw: "قَوانین", want: Rules},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := Resolve(tt.raw); !ok || got != tt.want {
				t.Fatalf("Resolve(%q) = (%q, %v), want (%q, true)", tt.raw, got, ok, tt.want)
			}
		})
	}
}

func TestResolveTextUsesLongestTriggerAndPreservesArgs(t *testing.T) {
	tests := []struct {
		name     string
		text     string
		wantID   ID
		wantArgs string
	}{
		{name: "longest wins", text: "حذف پین", wantID: Unpin},
		{name: "zwnj phrase", text: "پاک‌کردن‌اخطارها", wantID: ClearWarns},
		{name: "Persian letter variants", text: "تنظيم قوانين متن جدید", wantID: SetRules, wantArgs: "متن جدید"},
		{name: "multiline argument", text: "تنظیم خوشامد عنوان\nخط دوم", wantID: SetWelcome, wantArgs: "عنوان\nخط دوم"},
		{name: "auto lock with Persian digits", text: "تنظیم قفل خودکار ۲۳ ۷", wantID: NightMode, wantArgs: "۲۳ ۷"},
		{name: "auto lock status longest phrase", text: "وضعیت قفل خودکار", wantID: AutoLockStatus},
		// Found live 2026-08-29: settings/commands.json's "setforward"
		// entry used to register "قفل فوروارد" (and bare "فوروارد") as
		// its OWN Persian triggers, alongside every other lock's generic
		// "قفل <lock name>" grammar (commands.Lock + resolveLockCommand's
		// own "فوروارد" lock-name word, settings/enums.json's
		// lock_name.fwd). Being two words, "قفل فوروارد" outranked plain
		// "قفل" under this package's own longest-trigger-wins rule, so it
		// resolved straight to "setforward" with an empty argument
		// string — a command that requires an explicit on/off argument
		// and silently failed validation with no reply, while the
		// generic lock path (which needs no argument at all, matching
		// every other lock) was never reached. Fixed by dropping
		// setforward's Persian triggers entirely (its English
		// "setforward on/off" form is untouched) — this case pins that
		// "قفل فوروارد" now reaches the generic Lock command instead.
		{name: "forward lock no longer shadowed by setforward", text: "قفل فوروارد", wantID: Lock, wantArgs: "فوروارد"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotID, gotArgs, ok := ResolveText(tt.text)
			if !ok || gotID != tt.wantID || gotArgs != tt.wantArgs {
				t.Fatalf("ResolveText(%q) = (%q, %q, %v), want (%q, %q, true)",
					tt.text, gotID, gotArgs, ok, tt.wantID, tt.wantArgs)
			}
		})
	}
}

func TestRebuildIndexKeepsCanonicalIDsReserved(t *testing.T) {
	resetIndexForTest(t)
	rebuildIndex(map[string]map[string][]string{
		"kick": {"en": {"ban"}},
	})

	if got, ok := Resolve("ban"); !ok || got != Ban {
		t.Fatalf("canonical ID was shadowed: Resolve(\"ban\") = (%q, %v)", got, ok)
	}
}

func TestResolveIsSafeDuringIndexReload(t *testing.T) {
	resetIndexForTest(t)
	baseline := freshTriggerBaseline()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 200 {
			rebuildIndex(baseline)
		}
	}()
	go func() {
		defer wg.Done()
		for range 2_000 {
			if id, ok := Resolve("بن"); !ok || id != Ban {
				t.Errorf("Resolve during reload = (%q, %v), want (%q, true)", id, ok, Ban)
				return
			}
			if _, ok := Get(Ban); !ok {
				t.Error("Get(Ban) failed during reload")
				return
			}
		}
	}()
	wg.Wait()
}

func TestEveryEmbeddedTriggerResolvesToItsConfiguredCommand(t *testing.T) {
	catalog := freshTriggerBaseline()
	for _, spec := range registry {
		triggers := catalog[string(spec.ID)]
		if len(triggers) == 0 {
			t.Errorf("command %q has no embedded triggers", spec.ID)
			continue
		}
		for lang, words := range triggers {
			for _, word := range words {
				got, ok := Resolve(word)
				if !ok || got != spec.ID {
					t.Errorf("trigger %q (%s) for %q resolves to (%q, %v)",
						word, lang, spec.ID, got, ok)
				}
			}
		}
	}
}

func TestResolveForLanguagesAllowsOnlySelectedLanguagePlusCallerFallback(t *testing.T) {
	resetIndexForTest(t)
	catalog := freshTriggerBaseline()
	catalog["ban"]["tr"] = []string{"yasakla"}
	rebuildIndex(catalog)

	tests := []struct {
		name      string
		raw       string
		languages []string
		want      ID
		wantOK    bool
	}{
		{name: "Persian in Persian group", raw: "بن", languages: []string{"en", "fa"}, want: Ban, wantOK: true},
		{name: "English in Persian group", raw: "ban", languages: []string{"en", "fa"}, want: Ban, wantOK: true},
		{name: "Turkish rejected in Persian group", raw: "yasakla", languages: []string{"en", "fa"}},
		{name: "Turkish in Turkish group", raw: "yasakla", languages: []string{"en", "tr"}, want: Ban, wantOK: true},
		{name: "Persian rejected in Turkish group", raw: "بن", languages: []string{"en", "tr"}},
		{name: "regional tag uses base language", raw: "yasakla", languages: []string{"en", "tr-TR"}, want: Ban, wantOK: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ResolveForLanguages(tt.raw, tt.languages...)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("ResolveForLanguages(%q, %v) = (%q, %v), want (%q, %v)",
					tt.raw, tt.languages, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestResolveTextForLanguagesPreservesLongestPhrase(t *testing.T) {
	id, args, ok := ResolveTextForLanguages("قفل اینلاین", "en", "fa")
	if !ok || id != Lock || args != "اینلاین" {
		t.Fatalf("ResolveTextForLanguages = (%q, %q, %v), want (%q, %q, true)", id, args, ok, Lock, "اینلاین")
	}
	if _, _, ok := ResolveTextForLanguages("قفل اینلاین", "en", "tr"); ok {
		t.Fatal("Persian phrase resolved for an English+Turkish group")
	}
}

func TestSameAliasCanMeanDifferentCommandsInDifferentLanguages(t *testing.T) {
	resetIndexForTest(t)
	catalog := freshTriggerBaseline()
	catalog["ban"]["fa"] = append(catalog["ban"]["fa"], "مشترک")
	catalog["kick"]["tr"] = []string{"مشترک"}
	rebuildIndex(catalog)

	if got, ok := ResolveForLanguages("مشترک", "en", "fa"); !ok || got != Ban {
		t.Fatalf("Persian alias = (%q, %v), want (%q, true)", got, ok, Ban)
	}
	if got, ok := ResolveForLanguages("مشترک", "en", "tr"); !ok || got != Kick {
		t.Fatalf("Turkish alias = (%q, %v), want (%q, true)", got, ok, Kick)
	}
}
