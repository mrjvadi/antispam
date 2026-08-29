// Package locale is the single place user-facing text lives (prog.md §53:
// "All user-facing text must come from localization resources. Do not
// hard-code Persian or English strings inside business logic."). Every
// reply a service sends to a Telegram group goes through T(lang, key, ...)
// instead of being written as a Go string literal at the call site.
//
// The catalog itself lives in lang/*.json, not in Go source. lang/fa.json
// and lang/en.json are embedded into the binary at compile time (below),
// so the bot works correctly with zero external configuration — that
// guarantee is why the embed exists at all, not just the JSON move. An
// operator can additionally point LOCALE_LANG_DIR at a directory on disk
// (or a mounted ConfigMap/volume) to override individual keys or add
// entirely new languages without a rebuild; see reload.go.
package locale

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"strings"
	"sync"

	"github.com/mrjvadi/antispamV2/shared/telegramfmt"
	"gopkg.in/yaml.v3"
)

// Lang is a group's configured language — see groupsettings.Settings.Language.
type Lang string

const (
	Fa Lang = "fa"
	En Lang = "en"

	// DefaultLang is used whenever a group has no language set (empty
	// string) or an unrecognized one, and as the fallback source for any
	// key missing from a recognized language — the project is Persian-first.
	DefaultLang = Fa
)

// lang/*.json is a generated mirror, not a hand-edited source —
// settings/fa.json and settings/en.json (repo root) are where these
// actually get edited; //go:embed can't reach outside this package
// directory, so lang/*.json exists purely to satisfy that constraint. Run
// scripts/sync-embedded-locale.sh after editing settings/, and see
// settings_sync_test.go (repo root) for the guard that fails if the two
// ever drift.
//
//go:embed lang/*.json
var embeddedLangFS embed.FS

var (
	catalogMu sync.RWMutex
	// catalog is always non-nil after init(): loaded once from the
	// embedded files below, and swapped wholesale (never mutated in
	// place) by reload.go's Configure/reload loop. A reader takes
	// catalogMu.RLock and is never blocked by a load in progress for
	// longer than the swap itself.
	catalog map[Lang]map[string]string
)

func init() {
	msgs, err := loadCatalogFS(embeddedLangFS, "lang")
	if err != nil {
		// The embedded files are checked into the repo and compiled into
		// the binary — a failure here means the binary itself is broken,
		// not a runtime/config problem. No reasonable fallback exists.
		panic(fmt.Sprintf("locale: embedded catalog failed to load: %v", err))
	}
	catalog = msgs
}

// T renders message key in lang, formatting args with fmt.Sprintf if any
// are given. Falls back to DefaultLang if lang isn't a known catalog, then
// to the bare key string if the key exists in neither — this only happens
// for a genuinely missing translation, and a visible key beats a blank
// message or a panic.
func T(lang Lang, key string, args ...any) string {
	tmpl, ok := lookup(lang, key)
	if !ok {
		tmpl, ok = lookup(DefaultLang, key)
	}
	if !ok {
		return key
	}
	// {mention} arguments are matched by type and pulled out before
	// formatting, so the template's %-verbs number only what is left. See
	// mention.go for why they are substituted after Sprintf rather than
	// before.
	mentions, rest := splitMentionArgs(args)
	out := tmpl
	if len(rest) > 0 {
		out = fmt.Sprintf(tmpl, rest...)
	}
	out = expandMentions(out, mentions)
	// Applied after Sprintf, never before: a resolved emoji/<tg-emoji> tag
	// could in principle be misread as containing a %-verb by Sprintf if
	// this ran first, so {emoji:name} placeholders are expanded last —
	// see emoji_registry.go.
	return expandEmojiPlaceholders(out)
}

// TSafeHTML renders a trusted locale template while HTML-escaping every
// dynamic string argument. Numeric arguments retain their native formatting.
// Use this whenever user/admin/database text is interpolated into a Telegram
// HTML message; catalog markup remains trusted and readable.
func TSafeHTML(lang Lang, key string, args ...any) string {
	tmpl, ok := lookup(lang, key)
	if !ok {
		tmpl, ok = lookup(DefaultLang, key)
	}
	if !ok {
		return key
	}
	mentions, rest := splitMentionArgs(args)
	safe := make([]any, len(rest))
	for i, arg := range rest {
		if text, ok := arg.(string); ok {
			safe[i] = telegramfmt.EscapeHTML(text)
		} else {
			safe[i] = arg
		}
	}
	out := tmpl
	if len(safe) > 0 {
		out = fmt.Sprintf(tmpl, safe...)
	}
	// MentionValue.String escapes its own display name, so a mention needs
	// no second pass through the escaper here.
	out = expandMentions(out, mentions)
	return expandEmojiPlaceholders(out)
}

// TPlain is T()'s button-safe twin: identical lookup/Sprintf/fallback
// behavior, but {emoji:name} placeholders resolve through PlainEmoji
// instead of Emoji, so a registered premium id can never end up as a
// <tg-emoji> tag in the result. Use this — never T() — for any catalog
// key whose result becomes inline-keyboard button text; Telegram renders
// button labels as plain strings with no entity support at all, so an
// HTML tag there would be shown to the user literally.
func TPlain(lang Lang, key string, args ...any) string {
	tmpl, ok := lookup(lang, key)
	if !ok {
		tmpl, ok = lookup(DefaultLang, key)
	}
	if !ok {
		return key
	}
	// A button label is a plain string with no entity support, so a
	// {mention} here renders the user's name only — never the anchor tag,
	// which Telegram would display literally.
	mentions, rest := splitMentionArgs(args)
	out := tmpl
	if len(rest) > 0 {
		out = fmt.Sprintf(tmpl, rest...)
	}
	out = expandMentionsPlain(out, mentions)
	return expandEmojiPlaceholdersPlain(out)
}

// IsKnownLang reports whether lang has a loaded catalog right now — the
// embedded fa/en pair, plus anything LOCALE_LANG_DIR has added at runtime
// (reload.go), so this reflects the live set, not a hardcoded fa/en check.
// Used by the BCP 47 resolver (bcp47.go) to decide whether a candidate
// language tag actually resolves to something this instance can render.
func IsKnownLang(lang Lang) bool {
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	_, ok := catalog[lang]
	return ok
}

func lookup(lang Lang, key string) (string, bool) {
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	msgs, ok := catalog[lang]
	if !ok {
		return "", false
	}
	tmpl, ok := msgs[key]
	return tmpl, ok
}

// swapCatalog atomically replaces the whole in-memory catalog — the only
// write path, called by reload.go once a full replacement has been
// assembled. Never called with a partially-built map.
func swapCatalog(next map[Lang]map[string]string) {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	catalog = next
}

// snapshotCatalog returns a deep-enough copy of the current live catalog —
// used by tests to save/restore state around Configure. reload.go's reload
// loop deliberately does NOT start from this: see freshBaseline.
func snapshotCatalog() map[Lang]map[string]string {
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	return deepCopyCatalog(catalog)
}

// freshBaseline re-reads the embedded lang/*.json files into a brand-new
// map, independent of whatever is currently live. reload.go's reload loop
// rebuilds from this every tick rather than from snapshotCatalog(): if it
// started from the live (already-overridden) catalog instead, a key
// deleted from the override directory would never revert to its embedded
// default — the last-seen override would linger forever instead of only
// applying "while the file says so." The embedded FS is checked into the
// repo and known-good (init already proved it parses), so this cannot fail.
func freshBaseline() map[Lang]map[string]string {
	msgs, err := loadCatalogFS(embeddedLangFS, "lang")
	if err != nil {
		panic(fmt.Sprintf("locale: embedded catalog failed to reload: %v", err))
	}
	return msgs
}

func deepCopyCatalog(src map[Lang]map[string]string) map[Lang]map[string]string {
	out := make(map[Lang]map[string]string, len(src))
	for lang, msgs := range src {
		cp := make(map[string]string, len(msgs))
		maps.Copy(cp, msgs)
		out[lang] = cp
	}
	return out
}

// loadCatalogFS reads every "<code>.json" or "<code>.yaml" file directly
// inside dir (no recursion) from fsys and returns them keyed by language
// code. Works identically for the embedded baseline (embed.FS, via init
// above — always ".json", see lang/*.json's own doc comment) and for an
// external override directory (os.DirFS, via reload.go — ".yaml" since
// 2026-08-29, "قوانین داخل config") since both satisfy fs.FS — the two
// loading paths can never silently diverge on anything but which
// extension/decoder a given file uses.
func loadCatalogFS(fsys fs.FS, dir string) (map[Lang]map[string]string, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	out := make(map[Lang]map[string]string, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if isReservedLangDirFile(entry.Name()) {
			continue
		}
		var code string
		var decode func([]byte, any) error
		if c, ok := strings.CutSuffix(entry.Name(), ".yaml"); ok {
			code, decode = c, func(b []byte, v any) error { return yaml.Unmarshal(b, v) }
		} else if c, ok := strings.CutSuffix(entry.Name(), ".json"); ok {
			code, decode = c, json.Unmarshal
		} else {
			continue
		}
		if code == "" {
			continue
		}
		// path.Join, not a naive dir+"/"+name concat: when dir is "."
		// (every override-directory call site passes os.DirFS(dir) paired
		// with "."), a bare concat produces "./fa.yaml" — io/fs's
		// ValidPath rejects any "." path element, so fs.ReadFile fails
		// with "invalid argument" and every override is silently skipped.
		// path.Join cleans that away exactly the way fs.FS paths require.
		fullPath := path.Join(dir, entry.Name())
		raw, err := fs.ReadFile(fsys, fullPath)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", fullPath, err)
		}
		var msgs map[string]string
		if err := decode(raw, &msgs); err != nil {
			return nil, fmt.Errorf("parse %s/%s: %w", dir, entry.Name(), err)
		}
		out[Lang(strings.ToLower(code))] = msgs
	}
	return out, nil
}
