package cmdhandler

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"gopkg.in/yaml.v3"
)

// setupprofiles.go loads config/profiles/setup.yaml (2026-08-29, explicit
// user request: "بیرون از کد باشه داخل ی yaml" — outside the Go code, in
// a YAML file, under this project's existing config/ directory rather
// than a new location — "مگه ما فایل config نداریم چرا از قوانین پیروی
// نمیکنی"). Same shape as shared/commandengine.Init right next to its
// own call site in handler.go's New: a configRoot parameter, loaded once
// at Handler construction, fail-open on any error (missing file, bad
// YAML, no "chat" entry) rather than fatal — every /setup command keeps
// working through defaultSetupProfiles below exactly as if this file
// never existed.

// setupProfile is one /setup category's complete starting configuration
// — every field a profile can vary. applySetupPreset/setupLocksBlockKey/
// setupPresetLabelKeyFor (settingscommand.go) are the only readers; they
// don't know or care whether setupProfiles came from YAML or a Go
// literal.
type setupProfile struct {
	forwardLocked bool
	linksLocked   bool
	filesLocked   bool
	// labelKey names the locale key describing this profile in the
	// setup-complete confirmation — empty for "" (plain /setup), matching
	// this project's original confirmation text exactly (no extra line).
	labelKey string
	// locksBlockKey names the locale key listing which locks this
	// profile actually turned on.
	locksBlockKey string
}

// setupProfileYAML is config/profiles/setup.yaml's on-disk shape — one
// list entry per profile, same "- id: <name>, field: value" convention
// as config/locks/*.yaml (a flat catalog), not config/commands/**/*.yaml's
// richer per-command shape (a profile has no arguments/execution/
// messages of its own).
type setupProfileYAML struct {
	ID            string `yaml:"id"`
	ForwardLocked bool   `yaml:"forward_locked"`
	LinksLocked   bool   `yaml:"links_locked"`
	FilesLocked   bool   `yaml:"files_locked"`
	LabelKey      string `yaml:"label_key"`
	LocksBlockKey string `yaml:"locks_block_key"`
}

// defaultSetupProfiles is the fail-open fallback — a single safe "chat"
// profile keeps bare /setup (and every /setup category, via
// setupProfileFor's own "chat" fallback) working even with a completely
// missing or broken config/profiles/setup.yaml, matching
// commandengine.Init's own "never fatal to startup" discipline right
// next to this file's call site.
var defaultSetupProfiles = map[string]setupProfile{
	"chat": {
		forwardLocked: true, linksLocked: true, filesLocked: true,
		labelKey: "cmd.setup_preset_chat", locksBlockKey: "cmd.setup_locks_block",
	},
}

// setupProfiles is the single source of truth every /setup and
// /reinstall category reads from (via setupProfileFor) — starts as the
// fail-open default, replaced wholesale by loadSetupProfiles on success.
var setupProfiles = defaultSetupProfiles

// setupProfileFor resolves category to its profile, falling back to
// "chat" for "" and any unrecognized value.
func setupProfileFor(category string) setupProfile {
	if p, ok := setupProfiles[category]; ok {
		return p
	}
	return setupProfiles["chat"]
}

// loadSetupProfiles reads configRoot/profiles/setup.yaml and replaces the
// package-level setupProfiles table with its contents. Called once at
// Handler construction (handler.go's New), same call site and the same
// configRoot commandengine.Init already uses — it's the same config/
// directory, just a different subdirectory. A non-nil return means the
// file could not be read/parsed/trusted at all; the caller should log it
// at Warn and continue — setupProfiles simply stays at
// defaultSetupProfiles, so every /setup command keeps working with the
// one safe "chat" profile.
func loadSetupProfiles(configRoot string, log *logger.Logger) error {
	path := filepath.Join(configRoot, "profiles", "setup.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	var entries []setupProfileYAML
	if err := yaml.Unmarshal(raw, &entries); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}

	loaded := make(map[string]setupProfile, len(entries))
	for _, e := range entries {
		if e.ID == "" {
			log.Warn("setup profiles: skipping entry with no id", logger.String("path", path))
			continue
		}
		loaded[e.ID] = setupProfile{
			forwardLocked: e.ForwardLocked,
			linksLocked:   e.LinksLocked,
			filesLocked:   e.FilesLocked,
			labelKey:      e.LabelKey,
			locksBlockKey: e.LocksBlockKey,
		}
	}
	// "chat" is the fallback setupProfileFor gives "" and every
	// unrecognized category — a file missing it would silently break
	// bare /setup, so this is treated the same as a parse failure rather
	// than accepted as a partial, chat-less catalog.
	if _, ok := loaded["chat"]; !ok {
		return fmt.Errorf(`%s has no "chat" profile — required as the fallback for bare /setup`, path)
	}

	setupProfiles = loaded
	return nil
}
