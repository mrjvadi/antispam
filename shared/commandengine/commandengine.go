// Package commandengine is the declarative command engine's own root: it
// owns the one live Registry snapshot for the whole process and is the
// single place that wires shared/commands.Get to consult it — see
// Init and this file's own CurrentCommandSchemaVersion for the two halves
// of that contract.
//
// Subpackages (lexer/parser/registry/resolver/validator/executor) do the
// actual work; this file only glues them together and exposes the two
// entry points a service needs: Init (call once at startup) and
// LookupDefinition (call from the one integration point in
// services/command-handler/cmdhandler/handler.go's generic tail).
package commandengine

import (
	"fmt"
	"sync/atomic"

	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// CurrentCommandSchemaVersion (Phase 0, 2026-08-26) is this binary's own
// understanding of the command-definition shape
// (config/schemas/command.schema.json). Bumped by hand exactly once per
// change that adds/renames/removes a field the schema and every already-
// migrated YAML file must agree on — never per unrelated code change,
// following the exact same convention as
// groupsettings.CurrentAppVersion.
//
// Fail-closed, not fail-crash: a YAML file declaring a `version` greater
// than this constant is skipped at load with a logged warning (see
// registry.Load's VersionChecker parameter) — the command it would have
// defined simply falls back to the old hardcoded shared/commands
// registry, exactly as if the file didn't exist. A newer binary reading
// an OLDER file's version is always fine (only a *higher* declared
// version than this constant is rejected).
const CurrentCommandSchemaVersion = 1

// checkSchemaVersion is registry.Load's VersionChecker — kept as its own
// named function (not an inline closure at the Init call site) so its
// fail-closed contract is documented in exactly one place.
func checkSchemaVersion(declared int) error {
	if declared > CurrentCommandSchemaVersion {
		return fmt.Errorf("declares schema version %d, this binary only understands up to %d", declared, CurrentCommandSchemaVersion)
	}
	return nil
}

var live atomic.Pointer[registry.Registry]

// Init loads and validates every config/commands/**/*.yaml under
// configRoot (a directory containing both a commands/ and a schemas/
// subdirectory — see config/'s own top-level layout) and wires
// shared/commands.Get to consult the result before falling back to its
// own old hardcoded registry.
//
// Safe to call more than once (each call fully replaces the previous
// snapshot atomically, same pattern as shared/commands' own liveIndex) —
// a test constructing multiple Handlers is not a bug here. A non-nil
// return means configRoot itself could not be read at all (e.g. a
// container image that doesn't ship config/ yet); callers should log it
// at Warn and continue starting up regardless — every command reachable
// today keeps working through the old registry when this happens, by
// construction (see engineLookup below: an empty/absent Registry simply
// never matches anything, so Get's fallback always applies).
func Init(configRoot string, log *logger.Logger) error {
	reg, err := registry.Load(configRoot, checkSchemaVersion, log)
	live.Store(reg)
	commands.RegisterEngineLookup(engineLookup)
	return err
}

// engineLookup is shared/commands.EngineLookup's registered implementation
// — see RegisterEngineLookup's own doc comment in shared/commands for why
// this indirection (a function pointer commandengine plugs itself into,
// rather than shared/commands importing commandengine directly) is the
// mechanism that avoids an import cycle: commandengine already needs to
// import shared/commands (for the ID/Spec types), so the dependency can
// only point this one direction.
func engineLookup(id commands.ID, legacy commands.Spec, legacyOK bool) (commands.Spec, bool) {
	reg := live.Load()
	if reg == nil {
		return commands.Spec{}, false
	}
	def, ok := reg.ByLegacyID(string(id))
	if !ok {
		return commands.Spec{}, false
	}
	spec, err := def.ToLegacySpec(legacy, legacyOK)
	if err != nil {
		// A symbol table gap (e.g. a permission name with no mapping yet)
		// must never take a live command out of service — fall back to
		// the old registry exactly as if this definition didn't exist.
		return commands.Spec{}, false
	}
	return spec, true
}

// LookupDefinition returns the loaded declarative definition standing in
// for the old canonical ID (e.g. "ban"), if any — the one call
// services/command-handler/cmdhandler/handler.go's generic tail makes to
// decide whether to hand a command off to executor.Execute instead of
// falling through to the old switch below it.
func LookupDefinition(id commands.ID) (*registry.Definition, bool) {
	reg := live.Load()
	if reg == nil {
		return nil, false
	}
	return reg.ByLegacyID(string(id))
}
