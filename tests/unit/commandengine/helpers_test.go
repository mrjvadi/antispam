// helpers_test.go holds test helpers shared across the Phase 1 command
// test files (kick/mute/promote/demote/unban/unmute) added alongside
// ban_test.go's own Phase 0 helpers (repoRoot, spyDeps, baseEvent) in this
// same package — those are reused as-is, not duplicated. Kept in its own
// file rather than folded into ban_test.go, which the Phase 1 migration
// task deliberately leaves untouched.
package commandengine_test

import (
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine"
	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/commands"
)

// initEngineFor is ban_test.go's initEngine, generalized to any legacy
// command id — commandengine.Init is documented safe to call more than
// once per process (each call fully replaces the previous snapshot
// atomically), so every test in this package calling it independently is
// not a bug.
func initEngineFor(t *testing.T, id commands.ID) *registry.Definition {
	t.Helper()
	if err := commandengine.Init(filepath.Join(repoRoot(t), "config"), nil); err != nil {
		t.Fatalf("commandengine.Init error = %v", err)
	}
	def, ok := commandengine.LookupDefinition(id)
	if !ok {
		t.Fatalf("expected %q to resolve through the new engine", id)
	}
	return def
}
