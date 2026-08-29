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
	"gopkg.in/yaml.v3"
)

// triggers.json is a generated mirror, not a hand-edited source —
// config/locale/commands.yaml (2026-08-29: moved from settings/
// commands.json, "قوانین داخل config") is where this actually gets
// edited; //go:embed can't reach outside this package directory, so this
// file exists purely to satisfy that constraint. Run
// scripts/sync-embedded-locale.sh after editing, and see
// settings_sync_test.go (repo root) for the guard that fails if the two
// ever drift.
//
//go:embed triggers.json
var embeddedTriggersFS embed.FS

// triggersOverrideFile names config/locale/commands.yaml — still
// live-relayed by locale-service within ~1s of an edit (config/ is
// bind-mounted for that one service, see docker-compose.yml), same as
// before the move.
const triggersOverrideFile = "commands.yaml"

var reloadMu sync.Mutex

func loadTriggersJSON(raw []byte) map[string]map[string][]string {
	msgs, err := unmarshalNestedTriggers(raw)
	if err != nil {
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
// baseline plus <dir>/commands.yaml (if present) — the triggers.json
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
	// commands.yaml is YAML; unmarshalNestedTriggers only speaks JSON (it
	// also decodes the embedded baseline, which stays JSON) — bounce
	// through a generic decode + JSON re-encode first, same trick as
	// shared/locale's emoji registry and shared/enumwords' enum catalog.
	var generic map[string]map[string]map[string]any
	if err := yaml.Unmarshal(raw, &generic); err != nil {
		if log != nil {
			log.Warn("commands: reading trigger override failed — keeping previous catalog",
				logger.String("path", path), logger.Error(err))
		}
		return next
	}
	converted, err := json.Marshal(generic)
	if err != nil {
		if log != nil {
			log.Warn("commands: re-encoding trigger override failed — keeping previous catalog",
				logger.String("path", path), logger.Error(err))
		}
		return next
	}
	overrides, err := unmarshalNestedTriggers(converted)
	if err != nil {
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
// intended to be pointed at config/locale/ (commands.yaml lives alongside
// emoji.yaml there, both migrated off settings/ on 2026-08-29; only
// locale-service's own Start actually calls the equivalent of this in
// production — see this package's kv.go doc comment). dir == "" disables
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
