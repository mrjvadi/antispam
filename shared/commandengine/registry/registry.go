// Package registry loads and validates every config/commands/**/*.yaml
// file, fail-closed: a directory that can't be read yields an empty
// registry (every command falls back to the old hardcoded
// shared/commands table, exactly as if this package didn't exist yet), and
// a single malformed file is logged and skipped rather than aborting the
// whole load — matching the plan's explicit requirement that "a broken
// command definition never reaches runtime."
//
// This mirrors shared/commands.rebuildIndex's own shape (build a complete
// new index, publish it atomically) rather than mutating anything in
// place, for the same reason: readers must never observe a half-built
// registry.
package registry

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commandengine/validator"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"gopkg.in/yaml.v3"
)

// Registry is an immutable snapshot of every successfully loaded and
// validated command definition, indexed both by its own namespaced ID and
// by the legacy shared/commands.ID it replaces (when it declares one).
type Registry struct {
	byID       map[string]*Definition
	byLegacyID map[string]*Definition
	// Errors records every file that was skipped and why — nil on a
	// perfectly clean load, never nil-checked by production code (Init
	// only logs it), but useful for tests that want to assert a
	// deliberately malformed fixture was rejected.
	Errors []error
}

// LoadError names the file a load problem came from, so a caller logging
// or asserting on it doesn't have to string-match a bare error.
type LoadError struct {
	Path string
	Err  error
}

func (e *LoadError) Error() string { return fmt.Sprintf("%s: %v", e.Path, e.Err) }
func (e *LoadError) Unwrap() error { return e.Err }

// CurrentCommandSchemaVersionChecker is satisfied by
// shared/commandengine.CurrentCommandSchemaVersion's own check helper —
// accepted as a plain func so this package doesn't need to import the
// commandengine root package (which itself imports registry — that would
// cycle).
type VersionChecker func(declared int) error

// Load reads configRoot/commands/**/*.yaml, validates each against
// configRoot/schemas/command.schema.json, and decodes the ones that pass
// into Definitions. checkVersion (may be nil) is applied to each
// definition's declared version — see
// shared/commandengine.CurrentCommandSchemaVersion's own doc comment for
// the fail-closed contract this implements ("skip with a warning, never
// crash").
//
// A configRoot that doesn't exist at all (e.g. a container image that
// doesn't ship the config/ directory yet) is NOT an error condition this
// function panics or bubbles up as fatal for — it returns an empty
// Registry plus a descriptive error the caller can log at Warn and
// otherwise ignore, exactly like every command simply not having migrated
// yet.
func Load(configRoot string, checkVersion VersionChecker, log *logger.Logger) (*Registry, error) {
	reg := &Registry{
		byID:       make(map[string]*Definition),
		byLegacyID: make(map[string]*Definition),
	}

	schemaPath := filepath.Join(configRoot, "schemas", "command.schema.json")
	v, err := validator.Compile(schemaPath)
	if err != nil {
		return reg, fmt.Errorf("commandengine/registry: compile schema: %w", err)
	}

	commandsDir := filepath.Join(configRoot, "commands")
	var files []string
	walkErr := filepath.WalkDir(commandsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // surfaced below as the top-level "directory unreadable" error
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml") {
			files = append(files, path)
		}
		return nil
	})
	if walkErr != nil || len(files) == 0 {
		if _, statErr := os.Stat(commandsDir); statErr != nil {
			return reg, fmt.Errorf("commandengine/registry: %s not readable: %w", commandsDir, statErr)
		}
	}

	for _, path := range files {
		def, err := loadOne(path, v, checkVersion)
		if err != nil {
			le := &LoadError{Path: path, Err: err}
			reg.Errors = append(reg.Errors, le)
			if log != nil {
				log.Warn("commandengine: skipping malformed command definition",
					logger.String("path", path), logger.Error(err))
			}
			continue
		}
		if existing, dup := reg.byID[def.ID]; dup {
			le := &LoadError{Path: path, Err: fmt.Errorf("duplicate id %q, already loaded from %s", def.ID, existing.SourcePath)}
			reg.Errors = append(reg.Errors, le)
			if log != nil {
				log.Warn("commandengine: skipping duplicate command id", logger.String("path", path), logger.String("id", def.ID))
			}
			continue
		}
		reg.byID[def.ID] = def
		if def.LegacyID != "" {
			if existing, dup := reg.byLegacyID[def.LegacyID]; dup {
				le := &LoadError{Path: path, Err: fmt.Errorf("duplicate legacy_id %q, already loaded from %s", def.LegacyID, existing.SourcePath)}
				reg.Errors = append(reg.Errors, le)
				if log != nil {
					log.Warn("commandengine: skipping duplicate legacy_id", logger.String("path", path), logger.String("legacy_id", def.LegacyID))
				}
				delete(reg.byID, def.ID)
				continue
			}
			reg.byLegacyID[def.LegacyID] = def
		}
	}

	return reg, nil
}

func loadOne(path string, v *validator.Validator, checkVersion VersionChecker) (*Definition, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}

	var doc any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse yaml: %w", err)
	}
	if err := v.Validate(doc); err != nil {
		return nil, fmt.Errorf("schema validation: %w", err)
	}

	var def Definition
	if err := yaml.Unmarshal(raw, &def); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if def.ID == "" {
		return nil, fmt.Errorf("missing id")
	}
	if checkVersion != nil {
		if err := checkVersion(def.Version); err != nil {
			return nil, fmt.Errorf("version: %w", err)
		}
	}
	def.SourcePath = path
	return &def, nil
}

// ByID returns the definition for a namespaced engine id (e.g.
// "moderation.ban").
func (r *Registry) ByID(id string) (*Definition, bool) {
	if r == nil {
		return nil, false
	}
	d, ok := r.byID[id]
	return d, ok
}

// ByLegacyID returns the definition standing in for an old
// shared/commands.ID (e.g. "ban") — this is the fallback-wiring lookup
// shared/commandengine.engineLookup uses.
func (r *Registry) ByLegacyID(id string) (*Definition, bool) {
	if r == nil {
		return nil, false
	}
	d, ok := r.byLegacyID[id]
	return d, ok
}
