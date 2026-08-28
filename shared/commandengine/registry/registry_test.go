package registry_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// repoRoot finds the real repo root (marked by go.work), so these tests
// load the SAME on-disk config/ this project's binaries load — no
// separate fixture tree to drift out of sync with the real schema/YAML.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.work")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find repo root (go.work) from " + dir)
		}
		dir = parent
	}
}

func TestLoad_RealConfigLoadsBanAndOnlyBan(t *testing.T) {
	reg, err := registry.Load(filepath.Join(repoRoot(t), "config"), nil, nil)
	if err != nil {
		t.Fatalf("Load real config/ error = %v", err)
	}
	if len(reg.Errors) != 0 {
		t.Fatalf("Load real config/ produced unexpected errors: %v", reg.Errors)
	}

	def, ok := reg.ByLegacyID("ban")
	if !ok {
		t.Fatal("expected legacy id \"ban\" to resolve through the new registry")
	}
	if def.ID != "moderation.ban" {
		t.Errorf("def.ID = %q, want moderation.ban", def.ID)
	}
	action, err := def.Action()
	if err != nil || action != models.ActionBan {
		t.Errorf("def.Action() = %v, %v; want models.ActionBan, nil", action, err)
	}

	// Every other legacy command id genuinely NOT part of any migration
	// batch so far (mute/kick/promote/demote/unban/unmute migrated
	// alongside ban in Phase 1 — see TestLoad_RealConfigLoadsPhase1Batch
	// below; lock/unlock migrated separately, as the "settings_toggle"
	// shape — see TestLoad_RealConfigLoadsLockUnlock below; warn/exempt/
	// unexempt/addvip/removevip migrated in Phase 3 — see
	// TestLoad_RealConfigLoadsPhase3Batch below; settitle/cleartitle/
	// newfed/renamefed/joinfed/leavefed/fedinfo migrated in Phase 4 — see
	// TestLoad_RealConfigLoadsPhase4Batch below) must still fall back to
	// the old hardcoded registry — this is the fallback guarantee the
	// whole migration safety story depends on.
	for _, id := range []string{"panel", "info"} {
		if _, ok := reg.ByLegacyID(id); ok {
			t.Errorf("legacy id %q unexpectedly resolved through the new registry — not part of the Phase 1 migration batch", id)
		}
	}
}

// TestLoad_RealConfigLoadsPhase1Batch is the positive-side proof for the
// six commands Phase 1 added alongside ban: each must resolve through the
// new registry to the correct models.ActionType, matching what the OLD
// mapCommandToAction (services/command-handler/cmdhandler/permissions.go)
// already produced for the same command.
func TestLoad_RealConfigLoadsPhase1Batch(t *testing.T) {
	reg, err := registry.Load(filepath.Join(repoRoot(t), "config"), nil, nil)
	if err != nil {
		t.Fatalf("Load real config/ error = %v", err)
	}
	if len(reg.Errors) != 0 {
		t.Fatalf("Load real config/ produced unexpected errors: %v", reg.Errors)
	}

	cases := []struct {
		legacyID string
		wantID   string
		want     models.ActionType
	}{
		{"kick", "moderation.kick", models.ActionKick},
		{"mute", "moderation.mute", models.ActionMute},
		{"promote", "moderation.promote", models.ActionPromote},
		{"demote", "moderation.demote", models.ActionDemote},
		{"unban", "moderation.unban", models.ActionUnban},
		// unmute maps to models.ActionUnlock, NOT a separate ActionUnmute
		// (which doesn't exist) — see registry/symbols.go's own doc
		// comment on actionSymbols for why this is correct, not a typo.
		{"unmute", "moderation.unmute", models.ActionUnlock},
	}
	for _, c := range cases {
		def, ok := reg.ByLegacyID(c.legacyID)
		if !ok {
			t.Errorf("expected legacy id %q to resolve through the new registry", c.legacyID)
			continue
		}
		if def.ID != c.wantID {
			t.Errorf("legacy id %q: def.ID = %q, want %q", c.legacyID, def.ID, c.wantID)
		}
		action, err := def.Action()
		if err != nil || action != c.want {
			t.Errorf("legacy id %q: def.Action() = %v, %v; want %v, nil", c.legacyID, action, err, c.want)
		}
	}
}

// TestLoad_RealConfigLoadsLockUnlock proves lock/unlock now resolve
// through the new registry as "settings_toggle"-kind definitions, each
// mapping its execution.action symbol onto the real
// models.ActionLockGroup/ActionReopenGroup the OLD mapCommandToAction
// (services/command-handler/cmdhandler/permissions.go) already produced
// for the whole-group qualifier — that action symbol is ONLY consulted
// for that one branch (see executor.ExecuteLock's own doc comment), not
// for a named-lock toggle.
func TestLoad_RealConfigLoadsLockUnlock(t *testing.T) {
	reg, err := registry.Load(filepath.Join(repoRoot(t), "config"), nil, nil)
	if err != nil {
		t.Fatalf("Load real config/ error = %v", err)
	}
	if len(reg.Errors) != 0 {
		t.Fatalf("Load real config/ produced unexpected errors: %v", reg.Errors)
	}

	cases := []struct {
		legacyID   string
		wantID     string
		wantAction models.ActionType
		wantLocked bool
		wantMode   bool
	}{
		{"lock", "moderation.lock", models.ActionLockGroup, true, true},
		{"unlock", "moderation.unlock", models.ActionReopenGroup, false, false},
	}
	for _, c := range cases {
		def, ok := reg.ByLegacyID(c.legacyID)
		if !ok {
			t.Errorf("expected legacy id %q to resolve through the new registry", c.legacyID)
			continue
		}
		if def.ID != c.wantID {
			t.Errorf("legacy id %q: def.ID = %q, want %q", c.legacyID, def.ID, c.wantID)
		}
		if !def.IsSettingsToggle() {
			t.Errorf("legacy id %q: expected IsSettingsToggle() == true", c.legacyID)
		}
		action, err := def.Action()
		if err != nil || action != c.wantAction {
			t.Errorf("legacy id %q: def.Action() = %v, %v; want %v, nil", c.legacyID, action, err, c.wantAction)
		}
		if got := def.LockDirectionLocked(); got != c.wantLocked {
			t.Errorf("legacy id %q: LockDirectionLocked() = %v, want %v", c.legacyID, got, c.wantLocked)
		}
		if got := def.SupportsLockMode(); got != c.wantMode {
			t.Errorf("legacy id %q: SupportsLockMode() = %v, want %v", c.legacyID, got, c.wantMode)
		}
	}
}

// TestLoad_RealConfigLoadsPhase3Batch is this task's own positive-side
// proof: warn (execution.kind "warn_escalation") and exempt/unexempt/
// addvip/removevip (execution.kind "list_membership") all resolve through
// the new registry, with the shape-specific fields each executor
// consumes wired up correctly.
func TestLoad_RealConfigLoadsPhase3Batch(t *testing.T) {
	reg, err := registry.Load(filepath.Join(repoRoot(t), "config"), nil, nil)
	if err != nil {
		t.Fatalf("Load real config/ error = %v", err)
	}
	if len(reg.Errors) != 0 {
		t.Fatalf("Load real config/ produced unexpected errors: %v", reg.Errors)
	}

	warnDef, ok := reg.ByLegacyID("warn")
	if !ok {
		t.Fatal("expected legacy id \"warn\" to resolve through the new registry")
	}
	if warnDef.ID != "moderation.warn" {
		t.Errorf("legacy id \"warn\": def.ID = %q, want moderation.warn", warnDef.ID)
	}
	if !warnDef.IsWarnEscalation() {
		t.Error("moderation.warn: expected IsWarnEscalation() == true")
	}
	if action, err := warnDef.Action(); err != nil || action != models.ActionWarn {
		t.Errorf("moderation.warn: def.Action() = %v, %v; want models.ActionWarn, nil", action, err)
	}

	listCases := []struct {
		legacyID      string
		wantID        string
		wantList      string
		wantDirectAdd bool
	}{
		{"exempt", "users.exempt", "exemptions", true},
		{"unexempt", "users.unexempt", "exemptions", false},
		{"addvip", "users.addvip", "vip", true},
		{"removevip", "users.removevip", "vip", false},
	}
	for _, c := range listCases {
		def, ok := reg.ByLegacyID(c.legacyID)
		if !ok {
			t.Errorf("expected legacy id %q to resolve through the new registry", c.legacyID)
			continue
		}
		if def.ID != c.wantID {
			t.Errorf("legacy id %q: def.ID = %q, want %q", c.legacyID, def.ID, c.wantID)
		}
		if !def.IsListMembership() {
			t.Errorf("legacy id %q: expected IsListMembership() == true", c.legacyID)
		}
		if got := def.ListMembershipList(); got != c.wantList {
			t.Errorf("legacy id %q: ListMembershipList() = %q, want %q", c.legacyID, got, c.wantList)
		}
		if got := def.ListMembershipDirectionAdd(); got != c.wantDirectAdd {
			t.Errorf("legacy id %q: ListMembershipDirectionAdd() = %v, want %v", c.legacyID, got, c.wantDirectAdd)
		}
	}
}

func TestLoad_MissingDirectoryFailsClosed(t *testing.T) {
	reg, err := registry.Load(filepath.Join(t.TempDir(), "does-not-exist"), nil, nil)
	if err == nil {
		t.Fatal("expected an error for a missing config root")
	}
	if reg == nil {
		t.Fatal("Load must still return a usable, empty registry on error, not nil")
	}
	if _, ok := reg.ByLegacyID("ban"); ok {
		t.Fatal("an empty registry must never claim to resolve any legacy id")
	}
}

func TestLoad_MalformedFileIsSkippedNotFatal(t *testing.T) {
	root := t.TempDir()
	// Reuse the real schema so this test proves the actual load path
	// (schema compile + per-file validation), not a fixture schema of its
	// own that could drift from the real one.
	realSchema, err := os.ReadFile(filepath.Join(repoRoot(t), "config", "schemas", "command.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(root, "schemas", "command.schema.json"), realSchema)
	mustWrite(t, filepath.Join(root, "schemas", "lock.schema.json"), []byte(`{}`))
	mustWrite(t, filepath.Join(root, "schemas", "policy.schema.json"), []byte(`{}`))

	// One deliberately broken file (missing every required field) ...
	mustWrite(t, filepath.Join(root, "commands", "broken.yaml"), []byte("not_a_valid_field: true\n"))
	// ... alongside one good one, to prove a single bad file doesn't take
	// the whole load down.
	mustWrite(t, filepath.Join(root, "commands", "good.yaml"), []byte(goodMinimalYAML))

	reg, err := registry.Load(root, nil, nil)
	if err != nil {
		t.Fatalf("Load must not fail the whole batch over one bad file, got: %v", err)
	}
	if len(reg.Errors) != 1 {
		t.Fatalf("expected exactly 1 load error (the broken file), got %d: %v", len(reg.Errors), reg.Errors)
	}
	if _, ok := reg.ByID("moderation.good"); !ok {
		t.Fatal("the well-formed sibling file must still have loaded")
	}
}

func TestLoad_VersionCheckerRejectsTooNewSchema(t *testing.T) {
	root := t.TempDir()
	realSchema, err := os.ReadFile(filepath.Join(repoRoot(t), "config", "schemas", "command.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(root, "schemas", "command.schema.json"), realSchema)
	mustWrite(t, filepath.Join(root, "commands", "future.yaml"), []byte(futureVersionYAML))

	checker := func(declared int) error {
		if declared > 1 {
			return &tooNewErr{declared}
		}
		return nil
	}
	reg, err := registry.Load(root, checker, nil)
	if err != nil {
		t.Fatalf("Load error = %v", err)
	}
	if _, ok := reg.ByID("moderation.future"); ok {
		t.Fatal("a definition declaring a newer schema version than the checker allows must be skipped, not loaded")
	}
	if len(reg.Errors) != 1 {
		t.Fatalf("expected exactly 1 load error (the too-new file), got %d", len(reg.Errors))
	}
}

type tooNewErr struct{ declared int }

func (e *tooNewErr) Error() string { return "schema version too new" }

func mustWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

const goodMinimalYAML = `
id: moderation.good
version: 1
command:
  name: good
permission:
  required: [moderation.ban]
target:
  types: [user]
execution:
  action: BAN_USER
messages:
  success: cmd.mod_ban_done
audit:
  event: USER_BANNED
`

const futureVersionYAML = `
id: moderation.future
version: 999
command:
  name: future
permission:
  required: [moderation.ban]
target:
  types: [user]
execution:
  action: BAN_USER
messages:
  success: cmd.mod_ban_done
audit:
  event: USER_BANNED
`

// TestLoad_RealConfigLoadsPhase4Batch is this task's own positive-side
// proof: settitle/cleartitle (execution.kind "custom_title") and
// newfed/renamefed/joinfed/leavefed/fedinfo (execution.kind
// "federation_action") all resolve through the new registry, with the
// shape-specific fields each executor consumes wired up correctly.
func TestLoad_RealConfigLoadsPhase4Batch(t *testing.T) {
	reg, err := registry.Load(filepath.Join(repoRoot(t), "config"), nil, nil)
	if err != nil {
		t.Fatalf("Load real config/ error = %v", err)
	}
	if len(reg.Errors) != 0 {
		t.Fatalf("Load real config/ produced unexpected errors: %v", reg.Errors)
	}

	titleCases := []struct {
		legacyID string
		wantID   string
		wantSet  bool
	}{
		{"settitle", "users.settitle", true},
		{"cleartitle", "users.cleartitle", false},
	}
	for _, c := range titleCases {
		def, ok := reg.ByLegacyID(c.legacyID)
		if !ok {
			t.Errorf("expected legacy id %q to resolve through the new registry", c.legacyID)
			continue
		}
		if def.ID != c.wantID {
			t.Errorf("legacy id %q: def.ID = %q, want %q", c.legacyID, def.ID, c.wantID)
		}
		if !def.IsCustomTitle() {
			t.Errorf("legacy id %q: expected IsCustomTitle() == true", c.legacyID)
		}
		if got := def.CustomTitleDirectionSet(); got != c.wantSet {
			t.Errorf("legacy id %q: CustomTitleDirectionSet() = %v, want %v", c.legacyID, got, c.wantSet)
		}
	}

	fedCases := []struct {
		legacyID      string
		wantID        string
		wantOperation string
	}{
		{"newfed", "federation.newfed", "create"},
		{"renamefed", "federation.renamefed", "rename"},
		{"joinfed", "federation.joinfed", "join"},
		{"leavefed", "federation.leavefed", "leave"},
		{"fedinfo", "federation.fedinfo", "info"},
	}
	for _, c := range fedCases {
		def, ok := reg.ByLegacyID(c.legacyID)
		if !ok {
			t.Errorf("expected legacy id %q to resolve through the new registry", c.legacyID)
			continue
		}
		if def.ID != c.wantID {
			t.Errorf("legacy id %q: def.ID = %q, want %q", c.legacyID, def.ID, c.wantID)
		}
		if !def.IsFederationAction() {
			t.Errorf("legacy id %q: expected IsFederationAction() == true", c.legacyID)
		}
		if got := def.FederationOperation(); got != c.wantOperation {
			t.Errorf("legacy id %q: FederationOperation() = %q, want %q", c.legacyID, got, c.wantOperation)
		}
	}
}

// TestLoad_RealConfigLoadsSchedulePost is this task's own positive-side
// proof for scheduling.schedulepost (execution.kind
// "scheduled_post_action") — the remainder of Phase 4 alongside
// TestLoad_RealConfigLoadsNotesAndFilters below. listposts/pausepost/
// resumepost/cancelpost are deliberately NOT part of this batch (see
// executor/scheduledpost.go's own doc comment) and must still fall back
// to the old hardcoded registry.
func TestLoad_RealConfigLoadsSchedulePost(t *testing.T) {
	reg, err := registry.Load(filepath.Join(repoRoot(t), "config"), nil, nil)
	if err != nil {
		t.Fatalf("Load real config/ error = %v", err)
	}
	if len(reg.Errors) != 0 {
		t.Fatalf("Load real config/ produced unexpected errors: %v", reg.Errors)
	}

	def, ok := reg.ByLegacyID("schedulepost")
	if !ok {
		t.Fatal("expected legacy id \"schedulepost\" to resolve through the new registry")
	}
	if def.ID != "scheduling.schedulepost" {
		t.Errorf("def.ID = %q, want scheduling.schedulepost", def.ID)
	}
	if !def.IsScheduledPostAction() {
		t.Error("schedulepost: expected IsScheduledPostAction() == true")
	}
	if got := def.ScheduledPostOperation(); got != "create" {
		t.Errorf("schedulepost: ScheduledPostOperation() = %q, want create", got)
	}

	for _, id := range []string{"listposts", "pausepost", "resumepost", "cancelpost"} {
		if _, ok := reg.ByLegacyID(id); ok {
			t.Errorf("legacy id %q unexpectedly resolved through the new registry — not part of this migration batch", id)
		}
	}
}

// TestLoad_RealConfigLoadsNotesAndFilters is this task's own positive-side
// proof for notes.savenote/notes.clearnote/filters.savefilter/
// filters.stopfilter (execution.kind "named_entry"). getnote/listnotes/
// listfilters/clearfilters are deliberately NOT part of this batch (see
// executor/namedentry.go's own doc comment) and must still fall back to
// the old hardcoded registry.
func TestLoad_RealConfigLoadsNotesAndFilters(t *testing.T) {
	reg, err := registry.Load(filepath.Join(repoRoot(t), "config"), nil, nil)
	if err != nil {
		t.Fatalf("Load real config/ error = %v", err)
	}
	if len(reg.Errors) != 0 {
		t.Fatalf("Load real config/ produced unexpected errors: %v", reg.Errors)
	}

	cases := []struct {
		legacyID  string
		wantID    string
		wantEntry string
		wantAdd   bool
	}{
		{"save", "notes.savenote", "note", true},
		{"clearnote", "notes.clearnote", "note", false},
		{"filter", "filters.savefilter", "filter", true},
		{"stop", "filters.stopfilter", "filter", false},
	}
	for _, c := range cases {
		def, ok := reg.ByLegacyID(c.legacyID)
		if !ok {
			t.Errorf("expected legacy id %q to resolve through the new registry", c.legacyID)
			continue
		}
		if def.ID != c.wantID {
			t.Errorf("legacy id %q: def.ID = %q, want %q", c.legacyID, def.ID, c.wantID)
		}
		if !def.IsNamedEntry() {
			t.Errorf("legacy id %q: expected IsNamedEntry() == true", c.legacyID)
		}
		if got := def.NamedEntryType(); got != c.wantEntry {
			t.Errorf("legacy id %q: NamedEntryType() = %q, want %q", c.legacyID, got, c.wantEntry)
		}
		if got := def.NamedEntryDirectionAdd(); got != c.wantAdd {
			t.Errorf("legacy id %q: NamedEntryDirectionAdd() = %v, want %v", c.legacyID, got, c.wantAdd)
		}
	}

	for _, id := range []string{"get", "notes", "filters", "clearfilters"} {
		if _, ok := reg.ByLegacyID(id); ok {
			t.Errorf("legacy id %q unexpectedly resolved through the new registry — not part of this migration batch", id)
		}
	}
}

// TestLoad_RealConfigLoadsAllowLists is this task's own positive-side
// proof for moderation.allowmention/moderation.unallowmention/
// moderation.allowlink/moderation.unallowlink — a THIRD named_entry
// family (entry: "mention"/"domain") alongside note/filter. Phase 3
// originally left these unmigrated ("genuinely different shape, the
// shared parser doesn't yet support non-consume_rest required text
// args") — re-investigation found that reasoning didn't actually apply:
// like exempt.yaml/savenote.yaml, these commands declare no `arguments:`
// list at all, so the generic parser is never invoked; the real
// handleAllowMentionCommand/handleAllowLinkCommand read event.Args as one
// bare literal string themselves, exactly like notes/filters' own shape.
func TestLoad_RealConfigLoadsAllowLists(t *testing.T) {
	reg, err := registry.Load(filepath.Join(repoRoot(t), "config"), nil, nil)
	if err != nil {
		t.Fatalf("Load real config/ error = %v", err)
	}
	if len(reg.Errors) != 0 {
		t.Fatalf("Load real config/ produced unexpected errors: %v", reg.Errors)
	}

	cases := []struct {
		legacyID  string
		wantID    string
		wantEntry string
		wantAdd   bool
	}{
		{"allowmention", "moderation.allowmention", "mention", true},
		{"unallowmention", "moderation.unallowmention", "mention", false},
		{"allowlink", "moderation.allowlink", "domain", true},
		{"unallowlink", "moderation.unallowlink", "domain", false},
	}
	for _, c := range cases {
		def, ok := reg.ByLegacyID(c.legacyID)
		if !ok {
			t.Errorf("expected legacy id %q to resolve through the new registry", c.legacyID)
			continue
		}
		if def.ID != c.wantID {
			t.Errorf("legacy id %q: def.ID = %q, want %q", c.legacyID, def.ID, c.wantID)
		}
		if !def.IsNamedEntry() {
			t.Errorf("legacy id %q: expected IsNamedEntry() == true", c.legacyID)
		}
		if got := def.NamedEntryType(); got != c.wantEntry {
			t.Errorf("legacy id %q: NamedEntryType() = %q, want %q", c.legacyID, got, c.wantEntry)
		}
		if got := def.NamedEntryDirectionAdd(); got != c.wantAdd {
			t.Errorf("legacy id %q: NamedEntryDirectionAdd() = %v, want %v", c.legacyID, got, c.wantAdd)
		}
	}
}
