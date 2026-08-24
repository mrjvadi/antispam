package commands

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// triggers.json is a generated mirror, not a hand-edited source —
// settings/commands.json (repo root) is where this actually gets edited;
// //go:embed can't reach outside this package directory, so this file
// exists purely to satisfy that constraint. Run
// scripts/sync-embedded-locale.sh after editing settings/, and see
// settings_sync_test.go (repo root) for the guard that fails if the two
// ever drift.
//
//go:embed triggers.json
var embeddedTriggersFS embed.FS

// triggersOverrideFile is the reserved filename inside LOCALE_LANG_DIR that
// holds command-trigger overrides — same directory shared/locale already
// watches (via its own reserved "emoji.json"), so operators manage one
// directory, not one per dataset. Same reasoning as locale's reserved
// filenames: this is not a language, so it must never collide with one.
const triggersOverrideFile = "commands.json"

var reloadMu sync.Mutex

func loadTriggersJSON(raw []byte) map[string]map[string][]string {
	var msgs map[string]map[string][]string
	if err := json.Unmarshal(raw, &msgs); err != nil {
		panic(fmt.Sprintf("commands: embedded triggers.json failed to parse: %v", err))
	}
	return msgs
}

// freshTriggerBaseline re-reads the embedded triggers.json fresh — same
// "never build a reload on top of possibly-stale live state" reasoning as
// shared/locale's freshBaseline, so a key removed from an override reverts
// to its embedded default instead of lingering.
func freshTriggerBaseline() map[string]map[string][]string {
	raw, err := embeddedTriggersFS.ReadFile("triggers.json")
	if err != nil {
		panic(fmt.Sprintf("commands: embedded triggers.json failed to load: %v", err))
	}
	return loadTriggersJSON(raw)
}

// BuildTriggersFromDir rebuilds the full trigger catalog from the embedded
// baseline plus <dir>/commands.json (if present) — the triggers.json
// equivalent of shared/locale's BuildFromDir. No extra/-style subfolder:
// unlike a whole new language, adding a brand new command's triggers isn't
// meaningful without also adding the command's ID/Route/Perm in Go, so
// there's nothing here for a subfolder to auto-detect.
func BuildTriggersFromDir(dir string, log *logger.Logger) map[string]map[string][]string {
	next := freshTriggerBaseline()

	if dir == "" {
		return next
	}
	path := filepath.Join(dir, triggersOverrideFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		// Missing file is not an error — same "degrade to no override"
		// contract as every other layer in this project's config loading.
		return next
	}
	var overrides map[string]map[string][]string
	if err := json.Unmarshal(raw, &overrides); err != nil {
		if log != nil {
			log.Warn("commands: reading trigger override failed — keeping previous catalog",
				logger.String("path", path), logger.Error(err))
		}
		return next
	}
	mergeTriggers(next, overrides)
	return next
}

// mergeTriggers layers src on top of dst, per command ID and per language —
// an override file only needs to contain the languages/words it actually
// changes for a given command; anything else keeps the embedded default.
func mergeTriggers(dst, src map[string]map[string][]string) {
	for id, langs := range src {
		if dst[id] == nil {
			dst[id] = make(map[string][]string, len(langs))
		}
		maps.Copy(dst[id], langs)
	}
}

func reloadOnce(dir string, log *logger.Logger) {
	reloadMu.Lock()
	defer reloadMu.Unlock()
	rebuildIndex(BuildTriggersFromDir(dir, log))
}

// Configure points the trigger catalog at an external directory: loads it
// once immediately (blocking) and reloads every interval in the background
// until ctx is cancelled — same shape as shared/locale.Configure, and
// intended to be pointed at the very same LOCALE_LANG_DIR (commands.json
// lives alongside fa.json/en.json/emoji.json there). dir == "" disables
// the whole layer.
func Configure(ctx context.Context, dir string, interval time.Duration, log *logger.Logger) {
	if dir == "" {
		return
	}
	if interval <= 0 {
		interval = 15 * time.Minute
	}

	reloadOnce(dir, log)

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				reloadOnce(dir, log)
			}
		}
	}()
}
