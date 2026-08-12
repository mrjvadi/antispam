package locale

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func resetEmojiRegistryForTest(t *testing.T) {
	t.Helper()
	before := snapshotEmojiRegistry()
	t.Cleanup(func() { swapEmojiRegistry(before) })
}

func TestButtonStyle(t *testing.T) {
	resetEmojiRegistryForTest(t)
	swapEmojiRegistry(map[string]EmojiEntry{
		"back":       {Fallback: "🔙", Style: "danger"},
		"toggle_off": {Fallback: "🔴"}, // no Style set
	})

	if got := ButtonStyle("back"); got != "danger" {
		t.Fatalf("ButtonStyle(back) = %q, want \"danger\"", got)
	}
	if got := ButtonStyle("toggle_off"); got != "" {
		t.Fatalf("ButtonStyle(toggle_off) = %q, want \"\" (no style configured)", got)
	}
	if got := ButtonStyle("never_registered"); got != "" {
		t.Fatalf("ButtonStyle(unregistered) = %q, want \"\"", got)
	}
}

// TestConfigureOverridesButtonStyle pins that a button's color, like its
// icon and fallback, is fully controlled by settings/emoji.json — an
// operator can repoint "back" from danger to primary (or anything else)
// with a pure JSON edit, no code change.
func TestConfigureOverridesButtonStyle(t *testing.T) {
	resetCatalogForTest(t)
	resetEmojiRegistryForTest(t)
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "emoji.json"), `{"back":{"fallback":"🔙","style":"primary"}}`)

	if got := ButtonStyle("back"); got != "danger" {
		t.Fatalf("expected embedded baseline \"back\" style to be \"danger\" before override, got %q", got)
	}

	Configure(t.Context(), dir, time.Hour, nil)

	if got := ButtonStyle("back"); got != "primary" {
		t.Fatalf("style override didn't apply: got %q, want \"primary\"", got)
	}
}

// TestPlainEmojiNeverComposesPremiumTag pins the reason PlainEmoji exists
// at all: unlike Emoji()/{emoji:name} in T(), it must never wrap a
// registered premium id into a <tg-emoji> tag, since it's meant for
// inline-keyboard button text — Telegram renders button labels as plain
// strings with no entity support, so a premium tag there would show up
// literally.
func TestPlainEmojiNeverComposesPremiumTag(t *testing.T) {
	resetEmojiRegistryForTest(t)
	swapEmojiRegistry(map[string]EmojiEntry{"toggle_on": {Fallback: "✅", PremiumID: "12345"}})

	if got := PlainEmoji("toggle_on", "✅"); got != "✅" {
		t.Fatalf("PlainEmoji must ignore registered premium ids, got %q", got)
	}
}

func TestPlainEmojiFallsBackForUnknownName(t *testing.T) {
	resetEmojiRegistryForTest(t)
	swapEmojiRegistry(map[string]EmojiEntry{})

	if got := PlainEmoji("typo_name", "🔔"); got != "🔔" {
		t.Fatalf("PlainEmoji(unknown) = %q, want fallback %q", got, "🔔")
	}
}

func TestExpandEmojiPlaceholderKnownNameUnicodeFallback(t *testing.T) {
	resetEmojiRegistryForTest(t)
	swapEmojiRegistry(map[string]EmojiEntry{"lock": {Fallback: "🔒"}})

	if got := expandEmojiPlaceholders("{emoji:lock} title"); got != "🔒 title" {
		t.Fatalf("got %q, want %q", got, "🔒 title")
	}
}

func TestExpandEmojiPlaceholderKnownNamePremiumOverride(t *testing.T) {
	resetEmojiRegistryForTest(t)
	swapEmojiRegistry(map[string]EmojiEntry{"lock": {Fallback: "🔒", PremiumID: "12345"}})

	want := `<tg-emoji emoji-id="12345">🔒</tg-emoji> title`
	if got := expandEmojiPlaceholders("{emoji:lock} title"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestExpandEmojiPlaceholderUnknownNameLeftLiteral(t *testing.T) {
	resetEmojiRegistryForTest(t)
	swapEmojiRegistry(map[string]EmojiEntry{})

	if got := expandEmojiPlaceholders("{emoji:typo} title"); got != "{emoji:typo} title" {
		t.Fatalf("unknown placeholder should stay visible, got %q", got)
	}
}

func TestTExpandsEmojiPlaceholderAfterSprintf(t *testing.T) {
	resetCatalogForTest(t)
	resetEmojiRegistryForTest(t)
	swapEmojiRegistry(map[string]EmojiEntry{"idea": {Fallback: "💡"}})
	catalogMu.Lock()
	catalog[Fa]["test.emoji_key"] = "{emoji:idea} <b>%s</b>"
	catalogMu.Unlock()

	got := T(Fa, "test.emoji_key", "body")
	want := "💡 <b>body</b>"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestConfigureAddsBrandNewEmojiNameWithoutCodeChange pins the exact
// workflow this feature exists for: dropping a new name into
// <dir>/emoji.json and referencing it from <dir>/fa.json is enough to make
// a brand new {emoji:...} placeholder work end-to-end, with zero Go code
// touched.
func TestConfigureAddsBrandNewEmojiNameWithoutCodeChange(t *testing.T) {
	resetCatalogForTest(t)
	resetEmojiRegistryForTest(t)
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "emoji.json"), `{"emoji_active":{"fallback":"🟢"}}`)
	writeJSON(t, filepath.Join(dir, "fa.json"), `{"cmd.panel_close":"{emoji:emoji_active} بستن"}`)

	Configure(t.Context(), dir, time.Hour, nil)

	if got, want := T(Fa, "cmd.panel_close"), "🟢 بستن"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestConfigureOverridesEmojiFallbackOnKnownName(t *testing.T) {
	resetCatalogForTest(t)
	resetEmojiRegistryForTest(t)
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "emoji.json"), `{"lock":{"fallback":"🔐"}}`)

	if _, ok := emojiFallback("lock"); !ok {
		t.Fatal("expected embedded baseline to already register \"lock\"")
	}

	Configure(t.Context(), dir, time.Hour, nil)

	if got, ok := emojiFallback("lock"); !ok || got != "🔐" {
		t.Fatalf("override didn't apply: got %q, ok=%v", got, ok)
	}

	// A name the override file never mentions keeps its embedded default.
	if got, ok := emojiFallback("settings"); !ok || got == "" {
		t.Fatalf("untouched name lost its embedded default: got %q, ok=%v", got, ok)
	}
}

func TestConfigureRevertsEmojiFallbackWhenOverrideFileRemoved(t *testing.T) {
	resetCatalogForTest(t)
	resetEmojiRegistryForTest(t)
	dir := t.TempDir()
	overridePath := filepath.Join(dir, "emoji.json")
	writeJSON(t, overridePath, `{"lock":{"fallback":"🔐"}}`)

	original, _ := emojiFallback("lock")
	Configure(t.Context(), dir, time.Hour, nil)
	if got, _ := emojiFallback("lock"); got != "🔐" {
		t.Fatalf("override didn't apply: got %q", got)
	}

	if err := os.Remove(overridePath); err != nil {
		t.Fatal(err)
	}
	reloadEmojiOnce(dir, nil)

	if got, _ := emojiFallback("lock"); got != original {
		t.Fatalf("after removing the override file, got %q, want reverted to embedded default %q", got, original)
	}
}

// TestConfigureOverridesPremiumIDAlongsideFallback pins that an operator
// can set both halves of an entry (fallback + premium_id) from the exact
// same file — the whole reason PremiumID moved out of a separate
// PREMIUM_EMOJI_IDS environment variable and into this registry.
func TestConfigureOverridesPremiumIDAlongsideFallback(t *testing.T) {
	resetCatalogForTest(t)
	resetEmojiRegistryForTest(t)
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "emoji.json"), `{"toggle_on":{"fallback":"🟢","premium_id":"5983064643633943612"}}`)

	Configure(t.Context(), dir, time.Hour, nil)

	if got, ok := emojiPremiumID("toggle_on"); !ok || got != "5983064643633943612" {
		t.Fatalf("premium_id override didn't apply: got %q, ok=%v", got, ok)
	}
	if got, ok := emojiFallback("toggle_on"); !ok || got != "🟢" {
		t.Fatalf("fallback override didn't apply: got %q, ok=%v", got, ok)
	}
}

// emoji.json is a reserved filename, not a language: it must never show up
// as a selectable Lang, even when it lives right next to the real
// per-language override files in the same directory.
func TestEmojiJSONNeverTreatedAsALanguage(t *testing.T) {
	resetCatalogForTest(t)
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "emoji.json"), `{"lock":{"fallback":"🔐"}}`)

	Configure(t.Context(), dir, time.Hour, nil)

	if got := T(Lang("emoji"), "cmd.panel_close"); got != T(DefaultLang, "cmd.panel_close") {
		t.Fatalf("\"emoji\" must not become a language: got %q", got)
	}
}

// commands.json is shared/commands' own reserved override file, parked in
// this same LOCALE_LANG_DIR directory (see settings/README.md) — a real
// bug caught while wiring up settings/: the text catalog's directory scan
// misread it as a language literally named "commands" before
// isReservedLangDirFile also excluded it.
func TestCommandsJSONNeverTreatedAsALanguage(t *testing.T) {
	resetCatalogForTest(t)
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "commands.json"), `{"ban":{"fa":["بزن"]}}`)

	Configure(t.Context(), dir, time.Hour, nil)

	if got := T(Lang("commands"), "cmd.panel_close"); got != T(DefaultLang, "cmd.panel_close") {
		t.Fatalf("\"commands\" must not become a language: got %q", got)
	}
}
