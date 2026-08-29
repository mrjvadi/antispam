package cmdhandler

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"gopkg.in/yaml.v3"
)

// setupprofiles.go loads config/profiles/setup/*.yaml — one file per
// /setup ("نصب") / /reinstall ("نصب مجدد") category (2026-08-29, explicit
// user request: "فایل بندی کن" — split the single setup.yaml into one
// file per profile — and "هر کدوم هم باید همه ای تنظیماتی که برای گروه
// میشه رو داخل این بیاره": each profile carries a COMPLETE
// groupsettings.Settings snapshot, not just the 3 hand-picked fields the
// first cut of this file used). Loaded once at Handler construction,
// fail-open on any error exactly like shared/commandengine.Init right
// next to this file's own call site in handler.go's New.

// setupProfile is one /setup category's complete starting configuration.
// applySetupPreset/setupLocksBlockKey/setupPresetLabelKeyFor
// (settingscommand.go) are the only readers; they don't know or care
// whether setupProfiles came from YAML or the built-in fallback below.
type setupProfile struct {
	// settings is the FULL starting Settings document for this category —
	// applySetupPreset assigns it wholesale (`*s = p.settings`), the same
	// full-replacement this project's /setup and /reinstall have always
	// done for the two cases that ever reach this code (a brand-new group,
	// or an explicit /reinstall's deliberate "reset settings" request —
	// see settingscommand.go's own 2026-08-13 incident comment for why a
	// *plain* /setup re-run never reaches here at all).
	//
	// Two fields are deliberately NOT sourced from settings and are
	// overwritten by applySetupPreset right after the assignment:
	// AppVersion (system-managed, must always be groupsettings.
	// CurrentAppVersion, never profile data) and Policies (derived
	// automatically from whichever Block* field settings turned on, via
	// the same panelToggle tables /panel itself uses — so a profile only
	// ever needs to state the Block* value once, not a Block* bool AND a
	// separate matching PolicySpec).
	settings groupsettings.Settings
	// defaultProfile marks the one profile setupProfileFor falls back to
	// for "" (bare /setup, no category) and any unrecognized category —
	// exactly one loaded profile must set this.
	defaultProfile bool
	// labelKey names the locale key describing this profile in the
	// setup-complete confirmation — empty for "" (plain /setup), matching
	// this project's original confirmation text exactly (no extra line).
	labelKey string
	// locksBlockKey names the locale key listing which locks this
	// profile actually turned on.
	locksBlockKey string
}

// setupProfileYAML is one config/profiles/setup/<id>.yaml file's on-disk
// shape — a single profile object per file (not a list; "فایل بندی کن"
// asked for one file per profile, unlike config/locks/*.yaml's own
// single-file list-of-entries convention). settings is decoded generically
// here (map[string]any, arbitrary key set) and converted onto a real
// groupsettings.Settings value via a JSON round-trip in loadSetupProfiles
// — reusing Settings' own existing `json:"..."` tags rather than hand-
// duplicating ~90 field names as a second yaml-tagged struct.
type setupProfileYAML struct {
	ID            string         `yaml:"id"`
	Default       bool           `yaml:"default"`
	LabelKey      string         `yaml:"label_key"`
	LocksBlockKey string         `yaml:"locks_block_key"`
	Settings      map[string]any `yaml:"settings"`
}

// defaultSetupProfiles is the fail-open fallback — a single safe "chat"
// profile keeps bare /setup (and every /setup category, via
// setupProfileFor's own default-profile fallback) working even with a
// completely missing or broken config/profiles/setup directory, matching
// commandengine.Init's own "never fatal to startup" discipline right next
// to this file's call site.
var defaultSetupProfiles = map[string]setupProfile{
	"chat": {
		defaultProfile: true,
		labelKey:       "cmd.setup_preset_chat",
		locksBlockKey:  "cmd.setup_locks_block",
		settings: func() groupsettings.Settings {
			s := groupsettings.DefaultSettings()
			s.BlockTelegramService = true
			s.BlockUnknownBots = true
			s.BlockBotAdder = true
			s.BlockPublicCommands = true
			s.WelcomeEnabled = true
			s.BlockForwarded = true
			zero := 0
			s.MaxLinksAllowed = &zero
			s.BlockFiles = true
			return s
		}(),
	},
}

// setupProfiles is the single source of truth every /setup and /reinstall
// category reads from (via setupProfileFor) — starts as the fail-open
// default, replaced wholesale by loadSetupProfiles on success.
var setupProfiles = defaultSetupProfiles

// setupDefaultProfileID is the id setupProfileFor resolves "" and any
// unrecognized category to — kept alongside setupProfiles (not hardcoded
// as the string "chat") so which profile is the default is itself data,
// per the explicit 2026-08-29 request "ی ایدی دیفالت بزار که نصب بزنیم
// اون رو بگیره".
var setupDefaultProfileID = "chat"

// setupProfileFor resolves category to its profile, falling back to
// setupDefaultProfileID for "" and any unrecognized value.
func setupProfileFor(category string) setupProfile {
	if p, ok := setupProfiles[category]; ok {
		return p
	}
	return setupProfiles[setupDefaultProfileID]
}

// loadSetupProfiles reads every configRoot/profiles/setup/*.yaml file and
// replaces the package-level setupProfiles table with their contents.
// Called once at Handler construction (handler.go's New), same call site
// and the same configRoot commandengine.Init already uses. A non-nil
// return means the catalog could not be read/parsed/trusted at all; the
// caller should log it at Warn and continue — setupProfiles simply stays
// at defaultSetupProfiles, so every /setup command keeps working with the
// one safe "chat" profile.
func loadSetupProfiles(configRoot string) error {
	dir := filepath.Join(configRoot, "profiles", "setup")
	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		return fmt.Errorf("glob %s: %w", dir, err)
	}
	if len(files) == 0 {
		return fmt.Errorf("%s has no *.yaml profile files", dir)
	}

	loaded := make(map[string]setupProfile, len(files))
	defaultID := ""
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		var e setupProfileYAML
		if err := yaml.Unmarshal(raw, &e); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		if e.ID == "" {
			return fmt.Errorf("%s: missing id", path)
		}
		if _, dup := loaded[e.ID]; dup {
			return fmt.Errorf("%s: duplicate profile id %q", path, e.ID)
		}

		// settings arrives as a generic map (arbitrary keys, decoded by
		// yaml.v3) — bounce it through encoding/json onto the real
		// groupsettings.Settings struct so its own existing json tags
		// (block_forwarded, max_links_allowed, ...) do the field mapping,
		// rather than hand-maintaining a second yaml-tagged mirror of a
		// ~90-field struct.
		jsonBytes, err := json.Marshal(e.Settings)
		if err != nil {
			return fmt.Errorf("%s: re-encode settings: %w", path, err)
		}
		var settings groupsettings.Settings
		if err := json.Unmarshal(jsonBytes, &settings); err != nil {
			return fmt.Errorf("%s: decode settings: %w", path, err)
		}

		if e.Default {
			if defaultID != "" {
				return fmt.Errorf("%s: a default profile was already set by %q", path, defaultID)
			}
			defaultID = e.ID
		}

		loaded[e.ID] = setupProfile{
			settings:       settings,
			defaultProfile: e.Default,
			labelKey:       e.LabelKey,
			locksBlockKey:  e.LocksBlockKey,
		}
	}

	// defaultID is the fallback setupProfileFor gives "" and every
	// unrecognized category — a catalog with none (or more than one,
	// caught above) would silently break bare /setup, so this is treated
	// the same as a parse failure rather than accepted as a partial
	// catalog with no usable default.
	if defaultID == "" {
		return fmt.Errorf("%s: no profile is marked default: true", dir)
	}

	setupProfiles = loaded
	setupDefaultProfileID = defaultID
	return nil
}
