// Package enumwords is the two-way bridge between a fixed set of enum
// values (captcha type, points period, calendar months, ...) and the
// localized words a person types or reads for them — backed by
// config/locale/enums.yaml (2026-08-29: moved from settings/enums.json,
// explicit user request "قوانین داخل config" — enums.json never had
// settings/'s live-NATS-reload layer to begin with, see below, so this
// move is a pure relocation+reformat, not a behavior change), so a word
// list is a pure YAML edit, never a Go source change.
//
// Two directions, one catalog:
//   - Resolve: a word someone typed (a command argument like captcha
//     type, or free text) -> its canonical enum value. Before this
//     package existed, each caller hardcoded its own "fa"/"en" word pairs
//     directly inside a switch statement (e.g. `case "daily", "روزانه":`),
//     scattered across business logic — found 2026-08-18 at explicit
//     user request ("بعد که میخوایم زبان اضافه کنیم خیلی به هم ریخته
//     میشه"): adding a third language meant hunting down every such
//     switch across the codebase.
//   - DisplayWord: an enum value -> the word to show a person in that
//     language (e.g. rendering a Jalali month number back into "مرداد").
//     Added the same day, same request, after month names were first put
//     directly into settings/fa.json/en.json as ordinary locale.T() text
//     ("این‌ها رو باید مثل enums می‌ذاشتی چون داخل متن‌های ربات هم از
//     این‌ها استفاده می‌کنیم" — these are also needed for parsing, not
//     just display, so they belong in the one catalog that already does
//     both, not duplicated into locale.T()'s output-only catalog too).
//
// Deliberately simpler than shared/commands' own trigger catalog: no
// live-reload layer and no per-group custom-word override — these are
// small, fixed enums, not something a group admin ever needs to rename
// per-group the way a command trigger word can be. If that ever becomes a
// real requirement, it's a natural extension of this package, not a
// redesign.
package enumwords

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"gopkg.in/yaml.v3"
)

// enums.json is the embedded fail-open fallback — a full mirror of
// config/locale/enums.yaml as it stood at the last
// scripts/sync-embedded-locale.sh run, kept purely as a safety net for a
// process that somehow can't read its own config/ directory (a local dev
// invocation from the wrong working directory, a corrupted deploy).
// //go:embed can't reach outside this package directory, so a physical
// mirror has to live right here. See settings_sync_test.go (repo root)
// for the guard that fails if the two ever drift.
//
//go:embed enums.json
var embeddedFS embed.FS

// catalog key shape: "<enum>.<value>" -> {lang: [word, ...]}. Flat dotted
// keys match this codebase's existing PolicyKey-style naming convention
// (e.g. "media.photo", "content.reply") rather than a doubly-nested map.
var (
	// index: enum -> normalized word -> canonical value (Resolve's shape).
	index map[string]map[string]string
	// display: enum -> value -> lang -> primary display word, the first
	// word registered for that language (DisplayWord's shape) — the
	// reverse direction, built from the exact same catalog so the two
	// directions can never drift apart from each other.
	display map[string]map[string]map[string]string
)

func init() {
	index, display = buildCatalogs(loadCatalog())
}

// loadCatalog prefers config/locale/enums.yaml, read once here at process
// start — the same "read directly off disk, no live watch" contract every
// other config/ consumer uses (shared/commandengine.Init,
// setupprofiles.loadSetupProfiles). Falls back to the embedded mirror
// (enums.json below) on any error — missing directory, bad YAML — never
// panicking: this file is imported transitively by every service via
// shared/locale, so a bad config/ mount must degrade to the last known
// good catalog, not take down the whole fleet's text rendering.
func loadCatalog() []byte {
	configRoot := sharedcfg.Env("COMMAND_ENGINE_CONFIG_DIR", "config")
	path := filepath.Join(configRoot, "locale", "enums.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		return embeddedBaseline()
	}
	var doc map[string]map[string][]string
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return embeddedBaseline()
	}
	converted, err := json.Marshal(doc)
	if err != nil {
		return embeddedBaseline()
	}
	return converted
}

// embeddedBaseline panics on a malformed embedded file — same "this is a
// build-time invariant, not a runtime error" contract as shared/commands'
// own freshTriggerBaseline, since the embedded file is compiled into the
// binary and can never fail to parse in a healthy build.
func embeddedBaseline() []byte {
	raw, err := embeddedFS.ReadFile("enums.json")
	if err != nil {
		panic(fmt.Sprintf("enumwords: embedded enums.json failed to load: %v", err))
	}
	return raw
}

// buildCatalogs builds both Resolve's and DisplayWord's lookup shapes
// from raw (JSON-encoded, from either loadCatalog's disk read or its
// embedded fallback). Panics on malformed input — raw has already
// survived one successful decode+re-encode in loadCatalog, or is the
// embedded baseline (a build-time invariant), so a failure here would
// mean this function's own decode target has drifted from loadCatalog's,
// not a data-quality issue worth degrading gracefully for.
func buildCatalogs(raw []byte) (map[string]map[string]string, map[string]map[string]map[string]string) {
	var catalog map[string]map[string][]string
	if err := json.Unmarshal(raw, &catalog); err != nil {
		panic(fmt.Sprintf("enumwords: catalog failed to parse: %v", err))
	}

	idx := make(map[string]map[string]string)
	disp := make(map[string]map[string]map[string]string)
	for key, langs := range catalog {
		enum, value, ok := strings.Cut(key, ".")
		if !ok {
			panic(fmt.Sprintf("enumwords: catalog key %q missing '.'-separated enum prefix", key))
		}
		if idx[enum] == nil {
			idx[enum] = make(map[string]string)
		}
		if disp[enum] == nil {
			disp[enum] = make(map[string]map[string]string)
		}
		disp[enum][value] = make(map[string]string, len(langs))
		for lang, words := range langs {
			if len(words) > 0 {
				disp[enum][value][lang] = words[0]
			}
			for _, w := range words {
				idx[enum][normalize(w)] = value
			}
		}
	}
	return idx, disp
}

// normalize strips the zero-width non-joiner (used inside multi-part
// Persian words like "اضافه‌کننده‌ربات") and surrounding space, then
// lowercases — applied uniformly to both catalog words (in buildIndex)
// and lookup input (in Resolve), so a catalog entry that happens to
// contain a ZWNJ and a user's input that happens not to (or vice versa)
// still match. Mirrors locktext.go's own normalizeLockWord, folded in
// here so every enum gets it, not just lock names.
func normalize(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "‌", "")
	return strings.ToLower(s)
}

// Resolve looks up word (any registered language) against enum's
// catalog, returning its canonical value. word is matched
// case-insensitively with surrounding whitespace trimmed; Persian has no
// case to fold, so this only meaningfully affects English words.
func Resolve(enum, word string) (value string, ok bool) {
	words, found := index[enum]
	if !found {
		return "", false
	}
	value, ok = words[normalize(word)]
	return value, ok
}

// DisplayWord returns the word to show a person for enum's value, in
// lang (a plain string, e.g. "fa"/"en" — this package doesn't depend on
// shared/locale.Lang, so callers pass string(lang)). This is the first
// word settings/enums.json registers for (enum.value, lang) — the same
// word Resolve would parse back into value, so the two directions never
// drift out of sync with each other.
func DisplayWord(enum, lang, value string) (string, bool) {
	values, ok := display[enum]
	if !ok {
		return "", false
	}
	langs, ok := values[value]
	if !ok {
		return "", false
	}
	word, ok := langs[lang]
	return word, ok
}
