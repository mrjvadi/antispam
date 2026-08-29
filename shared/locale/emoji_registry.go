package locale

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"gopkg.in/yaml.v3"
)

// emojiRegistryFile names config/locale/emoji.yaml (2026-08-29: moved
// from settings/emoji.json, "قوانین داخل config" — still live-relayed
// over NATS by locale-service, just reading from config/ now, see
// docker-compose.yml's bind mount): it maps a logical emoji *name* (e.g.
// "lock") to its fallback unicode emoji and (optionally) a premium
// custom-emoji id, so a translation string can reference {emoji:lock}
// inline, or a UI button can carry a premium icon (see toggle_on in
// services/command-handler/cmdhandler/panel.go), without any Go code ever
// having to know that name exists. Adding a brand new placeholder
// anywhere is then a pure YAML edit: register the name here once, use it
// as many places as wanted.
//
// Both halves of an entry — the plain fallback and the premium id — live
// in the exact same file/name on purpose (config/locale/emoji.yaml is the
// one place to edit either), rather than the premium id living in a
// separate PREMIUM_EMOJI_IDS environment variable as it did before this
// file carried both: an operator editing the emoji story for this bot now
// has exactly one file to touch, distributed the same way (embedded
// baseline → disk override → NATS KV, see kv.go) as everything else.
const emojiRegistryFile = "emoji.yaml"

// embeddedEmojiRegistryFile is the embedded mirror's own filename — still
// JSON (shared/locale/lang/emoji.json), unrelated to the disk-override
// format change above: the embedded baseline never needed to change
// format, only the hand-edited source did (see the embed directive right
// below and scripts/sync-embedded-locale.sh, which now converts
// config/locale/emoji.yaml -> this file).
const embeddedEmojiRegistryFile = "emoji.json"

// commandsTriggersFile mirrors shared/commands' own triggersOverrideFile
// constant — duplicated here (not imported, to avoid locale depending on
// commands for one string) because shared/commands parks its own reserved
// override file, "commands.yaml" (2026-08-29: renamed from commands.json
// when it moved from settings/ to config/locale/), in this exact same
// directory fa.yaml/en.yaml now live in too. Without this, the text
// catalog's own loadCatalogFS would misread commands.yaml as a language
// literally named "commands".
const commandsTriggersFile = "commands.yaml"

// legacyCommandsTriggersFile is the pre-2026-08-29 filename — kept
// reserved defensively even though nothing should ever write it into
// config/locale/ again: loadCatalogFS now accepts ".json" overrides too
// (needed for the embedded lang/ scan above), so a stray commands.json
// left over from muscle memory would otherwise slip through and get
// misread as a language literally named "commands".
const legacyCommandsTriggersFile = "commands.json"

// enumsFile mirrors shared/enumwords' own loadCatalog target — duplicated
// here (not imported, to avoid locale depending on enumwords for one
// string) because enums.yaml lives in this exact same config/locale/
// directory as fa.yaml/en.yaml. Found live on 2026-08-29's deploy: this
// was missing entirely from the reserved list (enumwords didn't exist as
// a directory-mate of fa/en until fa/en's own migration into config/
// landed in the same commit), and every reload cycle logged a
// "cannot unmarshal !!map into string" warning while misreading it as a
// language literally named "enums" — fail-open kept the catalog correct,
// but the noise (and the underlying misread) is real.
const enumsFile = "enums.yaml"

// isReservedLangDirFile reports whether name is one of config/locale/'s
// non-language reserved files, so the text catalog's directory scan never
// mistakes another package's config file for a language.
//
// This same function also gates the EMBEDDED lang/ directory's own scan
// (freshBaseline -> loadCatalogFS(embeddedLangFS, "lang")) — lang/
// physically still holds emoji.json (the embedded mirror,
// embeddedEmojiRegistryFile) right next to fa.json/en.json, even though
// the hand-edited SOURCE moved to config/locale/emoji.yaml on 2026-08-29,
// so embeddedEmojiRegistryFile must stay reserved here regardless of what
// disk-override filename (emojiRegistryFile) is current. lang/ has no
// enums.json equivalent (enumwords' own embed lives in a different
// package directory entirely), so enumsFile only ever matters for the
// config/locale/ scan.
func isReservedLangDirFile(name string) bool {
	return name == emojiRegistryFile || name == embeddedEmojiRegistryFile ||
		name == commandsTriggersFile || name == legacyCommandsTriggersFile ||
		name == enumsFile
}

// EmojiEntry is one name's full configuration: the unicode emoji every
// client can render, the id of a premium custom emoji to prefer where
// Telegram accepts one (both optional), and — for a name used on a
// button — its Bot API 9.4 button color ("primary"/"success"/"danger",
// see ButtonStyle). An override replaces an entry wholesale, not
// per-field (same as every other override in this project replaces its
// whole JSON value) — an override that wants to keep an existing
// PremiumID/Style while changing Fallback (or vice versa) must repeat
// every field, not just the one that changed.
type EmojiEntry struct {
	Fallback  string `json:"fallback"`
	PremiumID string `json:"premium_id,omitempty"`
	Style     string `json:"style,omitempty"`
}

var (
	emojiRegistryMu sync.RWMutex
	emojiRegistry   map[string]EmojiEntry
)

func init() {
	emojiRegistry = mustLoadEmbeddedEmojiRegistry()
}

func mustLoadEmbeddedEmojiRegistry() map[string]EmojiEntry {
	raw, err := embeddedLangFS.ReadFile("lang/" + embeddedEmojiRegistryFile)
	if err != nil {
		panic(fmt.Sprintf("locale: embedded emoji registry failed to load: %v", err))
	}
	var entries map[string]EmojiEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		panic(fmt.Sprintf("locale: embedded emoji registry failed to parse: %v", err))
	}
	return entries
}

// emojiFallback looks up name's fallback unicode emoji. Reports false for
// an unregistered name so callers can leave a typo'd placeholder visible
// instead of silently swallowing it — same "a visible key beats a blank
// message" philosophy T() uses for a missing translation.
func emojiFallback(name string) (string, bool) {
	emojiRegistryMu.RLock()
	defer emojiRegistryMu.RUnlock()
	entry, ok := emojiRegistry[name]
	return entry.Fallback, ok
}

// emojiPremiumID looks up name's registered premium custom-emoji id. ok is
// false both when name is unregistered and when it's registered with no
// PremiumID set — callers must treat both the same way (no premium icon
// available), never send an empty id to Telegram.
func emojiPremiumID(name string) (string, bool) {
	emojiRegistryMu.RLock()
	defer emojiRegistryMu.RUnlock()
	entry, ok := emojiRegistry[name]
	if !ok || entry.PremiumID == "" {
		return "", false
	}
	return entry.PremiumID, true
}

// ButtonStyle returns name's configured Bot API 9.4 button color
// ("primary"/"success"/"danger") — shared/locale/lang/emoji.json,
// overridable via config/locale/emoji.yaml exactly like Fallback/PremiumID
// on the same entry — or "" when name is unregistered or has no style set,
// which is exactly the value InlineKeyboardButton.Style needs to leave
// the field unset (json:",omitempty") and get the client's own default
// look. Reuses the emoji registry rather than a separate config surface:
// a button's color and its icon are configured in the exact same place,
// under the exact same name.
func ButtonStyle(name string) string {
	emojiRegistryMu.RLock()
	defer emojiRegistryMu.RUnlock()
	return emojiRegistry[name].Style
}

// PlainEmoji returns name's configured unicode emoji (shared/locale/lang/
// emoji.json, overridable via config/locale/emoji.yaml), or fallback if
// name isn't registered. Unlike Emoji() / {emoji:name} in T(), this never
// composes a <tg-emoji> tag — it exists specifically for inline-keyboard
// button *text*, where Telegram renders labels as plain strings with no
// entity support at all, so a premium tag there would show up to the user
// as literal HTML. Use Emoji()/{emoji:name} in message bodies; use
// PlainEmoji for button text; use PremiumEmojiID (premium.go) for Bot API
// 9.4's dedicated button icon field.
func PlainEmoji(name, fallback string) string {
	if v, ok := emojiFallback(name); ok {
		return v
	}
	return fallback
}

func swapEmojiRegistry(next map[string]EmojiEntry) {
	emojiRegistryMu.Lock()
	defer emojiRegistryMu.Unlock()
	emojiRegistry = next
}

// snapshotEmojiRegistry returns a copy of the live registry — used by tests
// to save/restore state the same way snapshotCatalog does for the text
// catalog.
func snapshotEmojiRegistry() map[string]EmojiEntry {
	emojiRegistryMu.RLock()
	defer emojiRegistryMu.RUnlock()
	cp := make(map[string]EmojiEntry, len(emojiRegistry))
	maps.Copy(cp, emojiRegistry)
	return cp
}

// freshEmojiBaseline re-reads the embedded registry fresh, independent of
// whatever is currently live — mirrors locale.go's freshBaseline for the
// same reason: a reload must be able to revert a removed override key
// back to its embedded default instead of the last-seen value lingering.
func freshEmojiBaseline() map[string]EmojiEntry {
	return mustLoadEmbeddedEmojiRegistry()
}

// BuildEmojiFromDir rebuilds the full emoji registry from the embedded
// baseline plus <dir>/emoji.yaml (if present) — the emoji-registry
// equivalent of BuildFromDir. There is no extra/ subfolder concept here:
// adding a brand new emoji name is already a zero-Go-code YAML edit
// without one, so the extra layer BuildFromDir needs for whole new
// *languages* has nothing to mirror here.
func BuildEmojiFromDir(dir string, log *logger.Logger) map[string]EmojiEntry {
	next := freshEmojiBaseline()

	if dir == "" {
		return next
	}
	path := filepath.Join(dir, emojiRegistryFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		// Missing file (not configured, or nothing to override yet) is
		// not an error — same "degrade to no override" contract as the
		// text catalog's override loading.
		return next
	}
	// Decode via a generic map first, then bounce through JSON onto
	// EmojiEntry — reuses that struct's existing json tags (fallback,
	// premium_id, style) directly, no need for a second yaml-tagged
	// mirror of a 3-field struct.
	var rawEntries map[string]map[string]any
	if err := yaml.Unmarshal(raw, &rawEntries); err != nil {
		if log != nil {
			log.Warn("locale: reading emoji registry override failed — keeping previous registry",
				logger.String("path", path), logger.Error(err))
		}
		return next
	}
	converted, err := json.Marshal(rawEntries)
	if err != nil {
		if log != nil {
			log.Warn("locale: re-encoding emoji registry override failed — keeping previous registry",
				logger.String("path", path), logger.Error(err))
		}
		return next
	}
	var overrides map[string]EmojiEntry
	if err := json.Unmarshal(converted, &overrides); err != nil {
		if log != nil {
			log.Warn("locale: reading emoji registry override failed — keeping previous registry",
				logger.String("path", path), logger.Error(err))
		}
		return next
	}
	maps.Copy(next, overrides)
	return next
}

func reloadEmojiOnce(dir string, log *logger.Logger) {
	swapEmojiRegistry(BuildEmojiFromDir(dir, log))
}

// emojiPlaceholderRE matches {emoji:name} tokens inside a catalog string —
// see expandEmojiPlaceholders.
var emojiPlaceholderRE = regexp.MustCompile(`\{emoji:([a-zA-Z0-9_]+)\}`)

// expandEmojiPlaceholders replaces every {emoji:name} token in s with its
// resolved emoji (premium custom emoji if name has one registered,
// otherwise its plain unicode fallback) — called by T() after Sprintf so a
// %-verb inside a resolved emoji/tag can never be misinterpreted as a
// format directive. An unknown name is left as the literal "{emoji:name}"
// text rather than silently vanishing, so a typo in a JSON edit is
// immediately visible in the bot's own output.
func expandEmojiPlaceholders(s string) string {
	return expandEmojiPlaceholdersWith(s, Emoji)
}

// expandEmojiPlaceholdersPlain is expandEmojiPlaceholders' button-safe
// twin — called by TPlain() for any catalog key that ends up as
// inline-keyboard button text. It resolves the exact same {emoji:name}
// syntax but through PlainEmoji instead of Emoji, so a registered premium
// id can never leak a <tg-emoji> tag into a button label, which Telegram
// would then show to the user as literal HTML (buttons have no entity
// support at all). Both message bodies and buttons can therefore use the
// identical {emoji:name} placeholder syntax in the catalog — which
// resolver applies is decided entirely by whether Go code calls T() or
// TPlain(), never by the catalog content itself.
func expandEmojiPlaceholdersPlain(s string) string {
	return expandEmojiPlaceholdersWith(s, func(name, fallback string) string { return PlainEmoji(name, fallback) })
}

func expandEmojiPlaceholdersWith(s string, resolve func(name, fallback string) string) string {
	// Cheap pre-check so the common case (a template with no emoji
	// placeholder at all) skips the regexp engine entirely — most catalog
	// keys never reference one.
	if !strings.Contains(s, "{emoji:") {
		return s
	}
	return emojiPlaceholderRE.ReplaceAllStringFunc(s, func(match string) string {
		sub := emojiPlaceholderRE.FindStringSubmatch(match)
		name := sub[1]
		fallback, ok := emojiFallback(name)
		if !ok {
			return match
		}
		return resolve(name, fallback)
	})
}
