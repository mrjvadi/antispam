package commandengine_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine"
	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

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

// TestInit_BanResolvesThroughTheNewEngine is the end-to-end proof of the
// Phase 0 fallback mechanism itself: after Init loads the real config/,
// shared/commands.Get("ban") — completely unmodified call sites in
// permissions.go/handler.go/routemessage.go all call exactly this — is
// answered by the new YAML-backed definition, not the old hardcoded
// registry entry, while producing the SAME Route/Perm/Target values that
// entry already had (so nothing downstream can tell the difference).
func TestInit_BanResolvesThroughTheNewEngine(t *testing.T) {
	if err := commandengine.Init(filepath.Join(repoRoot(t), "config"), nil); err != nil {
		t.Fatalf("Init error = %v", err)
	}

	def, ok := commandengine.LookupDefinition(commands.Ban)
	if !ok {
		t.Fatal("expected commands.Ban to resolve through the new engine after Init")
	}
	if def.ID != "moderation.ban" {
		t.Errorf("def.ID = %q, want moderation.ban", def.ID)
	}

	spec, ok := commands.Get(commands.Ban)
	if !ok {
		t.Fatal("commands.Get(Ban) ok = false, want true")
	}
	if spec.Perm != groupsettings.PermBan {
		t.Errorf("spec.Perm = %d, want groupsettings.PermBan (%d)", spec.Perm, groupsettings.PermBan)
	}
	if spec.Target != commands.TargetUser {
		t.Errorf("spec.Target = %v, want commands.TargetUser", spec.Target)
	}
	if spec.Route != commands.RouteCommand {
		t.Errorf("spec.Route = %v, want commands.RouteCommand", spec.Route)
	}
}

// TestInit_EveryOtherCommandFallsBackUnchanged pins the single most
// important safety property of the whole migration: loading the new
// engine must not change the answer for any command it hasn't migrated.
// Phase 1 (2026-08-26) migrated mute/kick/promote/demote/unban/unmute
// alongside ban, a later task migrated lock/unlock (the "settings_toggle"
// shape), Phase 3 migrated warn/exempt/unexempt/addvip/removevip, and
// Phase 4 migrated settitle/cleartitle/newfed/renamefed/joinfed/leavefed/
// fedinfo — this list now names commands still answered by the OLD
// hardcoded registry (shared/commands/commands.go); see
// shared/commandengine/registry/registry_test.go's
// TestLoad_RealConfigLoadsPhase1Batch, TestLoad_RealConfigLoadsLockUnlock,
// TestLoad_RealConfigLoadsPhase3Batch and TestLoad_RealConfigLoadsPhase4Batch
// for the positive-side proof that the migrated ids DO now resolve through
// the new engine.
func TestInit_EveryOtherCommandFallsBackUnchanged(t *testing.T) {
	before := map[commands.ID]commands.Spec{}
	for _, id := range []commands.ID{commands.Panel, commands.Info} {
		spec, ok := commands.Get(id)
		if !ok {
			t.Fatalf("commands.Get(%q) ok = false before Init", id)
		}
		before[id] = spec
	}

	if err := commandengine.Init(filepath.Join(repoRoot(t), "config"), nil); err != nil {
		t.Fatalf("Init error = %v", err)
	}

	for id, want := range before {
		got, ok := commands.Get(id)
		if !ok {
			t.Fatalf("commands.Get(%q) ok = false after Init", id)
		}
		// Spec.Triggers is a map, so compare the fields Get's engine
		// hand-off could actually change, not the whole struct.
		if got.ID != want.ID || got.Route != want.Route || got.Perm != want.Perm || got.Target != want.Target {
			t.Errorf("commands.Get(%q) changed after Init: before=%+v after=%+v", id, want, got)
		}
		if _, ok := commandengine.LookupDefinition(id); ok {
			t.Errorf("LookupDefinition(%q) unexpectedly found a definition — this id is not part of the Phase 1 migration batch", id)
		}
	}
}

// TestInit_Phase1CommandsResolveThroughTheNewEngine is the Phase 1
// counterpart of TestInit_BanResolvesThroughTheNewEngine above: proves
// mute/kick/promote/demote/unban/unmute now resolve through the new
// YAML-backed registry too, each producing the same Route/Perm/Target the
// OLD hardcoded registry entry already had for it (shared/commands/
// commands.go) — so nothing downstream (permission gate, dispatcher) can
// tell the difference.
func TestInit_Phase1CommandsResolveThroughTheNewEngine(t *testing.T) {
	if err := commandengine.Init(filepath.Join(repoRoot(t), "config"), nil); err != nil {
		t.Fatalf("Init error = %v", err)
	}

	cases := []struct {
		id   commands.ID
		perm int
	}{
		{commands.Mute, groupsettings.PermMute},
		{commands.Kick, groupsettings.PermBan},
		{commands.Promote, groupsettings.PermManageAdmins},
		{commands.Demote, groupsettings.PermManageAdmins},
		{commands.Unban, groupsettings.PermBan},
		{commands.Unmute, groupsettings.PermMute},
	}
	for _, c := range cases {
		if _, ok := commandengine.LookupDefinition(c.id); !ok {
			t.Errorf("expected commands.%s to resolve through the new engine after Init", c.id)
			continue
		}
		spec, ok := commands.Get(c.id)
		if !ok {
			t.Errorf("commands.Get(%q) ok = false", c.id)
			continue
		}
		if spec.Perm != c.perm {
			t.Errorf("commands.Get(%q).Perm = %d, want %d", c.id, spec.Perm, c.perm)
		}
		if spec.Target != commands.TargetUser {
			t.Errorf("commands.Get(%q).Target = %v, want commands.TargetUser", c.id, spec.Target)
		}
		if spec.Route != commands.RouteCommand {
			t.Errorf("commands.Get(%q).Route = %v, want commands.RouteCommand", c.id, spec.Route)
		}
	}
}

// TestInit_LockUnlockResolveThroughTheNewEngine is this task's own
// counterpart of TestInit_Phase1CommandsResolveThroughTheNewEngine above:
// lock/unlock now resolve through the new "settings_toggle"-kind
// registry, each producing the SAME Route/Perm/Target the OLD hardcoded
// registry entry already had (groupsettings.PermConfig, TargetNone) — so
// the upstream permission gate and dispatcher's target-resolution skip
// still behave identically.
func TestInit_LockUnlockResolveThroughTheNewEngine(t *testing.T) {
	if err := commandengine.Init(filepath.Join(repoRoot(t), "config"), nil); err != nil {
		t.Fatalf("Init error = %v", err)
	}

	cases := []struct {
		id        commands.ID
		wantID    string
		direction string
	}{
		{commands.Lock, "moderation.lock", "lock"},
		{commands.Unlock, "moderation.unlock", "unlock"},
	}
	for _, c := range cases {
		def, ok := commandengine.LookupDefinition(c.id)
		if !ok {
			t.Errorf("expected commands.%s to resolve through the new engine after Init", c.id)
			continue
		}
		if def.ID != c.wantID {
			t.Errorf("commands.%s: def.ID = %q, want %q", c.id, def.ID, c.wantID)
		}
		if !def.IsSettingsToggle() {
			t.Errorf("commands.%s: expected IsSettingsToggle() == true", c.id)
		}
		wantLocked := c.direction == "lock"
		if def.LockDirectionLocked() != wantLocked {
			t.Errorf("commands.%s: LockDirectionLocked() = %v, want %v", c.id, def.LockDirectionLocked(), wantLocked)
		}

		spec, ok := commands.Get(c.id)
		if !ok {
			t.Errorf("commands.Get(%q) ok = false", c.id)
			continue
		}
		if spec.Perm != groupsettings.PermConfig {
			t.Errorf("commands.Get(%q).Perm = %d, want groupsettings.PermConfig (%d)", c.id, spec.Perm, groupsettings.PermConfig)
		}
		if spec.Target != commands.TargetNone {
			t.Errorf("commands.Get(%q).Target = %v, want commands.TargetNone", c.id, spec.Target)
		}
		if spec.Route != commands.RouteCommand {
			t.Errorf("commands.Get(%q).Route = %v, want commands.RouteCommand", c.id, spec.Route)
		}
	}

	// Only "lock" supports a trailing mode word — "unlock" never does
	// (see lock.yaml/unlock.yaml's own settings_toggle.supports_mode).
	lockDef, _ := commandengine.LookupDefinition(commands.Lock)
	if !lockDef.SupportsLockMode() {
		t.Error("moderation.lock: expected SupportsLockMode() == true")
	}
	unlockDef, _ := commandengine.LookupDefinition(commands.Unlock)
	if unlockDef.SupportsLockMode() {
		t.Error("moderation.unlock: expected SupportsLockMode() == false")
	}
}

// TestInit_Phase3CommandsResolveThroughTheNewEngine is this task's own
// counterpart of TestInit_Phase1CommandsResolveThroughTheNewEngine/
// TestInit_LockUnlockResolveThroughTheNewEngine above: warn (the
// "warn_escalation" shape) and exempt/unexempt/addvip/removevip (the
// "list_membership" shape) now resolve through the new YAML-backed
// registry, each producing the same Route/Perm/Target the OLD hardcoded
// registry entry already had for it, so nothing downstream can tell the
// difference.
func TestInit_Phase3CommandsResolveThroughTheNewEngine(t *testing.T) {
	if err := commandengine.Init(filepath.Join(repoRoot(t), "config"), nil); err != nil {
		t.Fatalf("Init error = %v", err)
	}

	cases := []struct {
		id   commands.ID
		perm int
	}{
		{commands.Warn, groupsettings.PermWarn},
		{commands.Exempt, groupsettings.PermConfig},
		{commands.Unexempt, groupsettings.PermConfig},
		{commands.AddVIP, groupsettings.PermConfig},
		{commands.RemoveVIP, groupsettings.PermConfig},
	}
	for _, c := range cases {
		if _, ok := commandengine.LookupDefinition(c.id); !ok {
			t.Errorf("expected commands.%s to resolve through the new engine after Init", c.id)
			continue
		}
		spec, ok := commands.Get(c.id)
		if !ok {
			t.Errorf("commands.Get(%q) ok = false", c.id)
			continue
		}
		if spec.Perm != c.perm {
			t.Errorf("commands.Get(%q).Perm = %d, want %d", c.id, spec.Perm, c.perm)
		}
		if spec.Target != commands.TargetUser {
			t.Errorf("commands.Get(%q).Target = %v, want commands.TargetUser", c.id, spec.Target)
		}
		if spec.Route != commands.RouteCommand {
			t.Errorf("commands.Get(%q).Route = %v, want commands.RouteCommand", c.id, spec.Route)
		}
	}

	warnDef, _ := commandengine.LookupDefinition(commands.Warn)
	if !warnDef.IsWarnEscalation() {
		t.Error("moderation.warn: expected IsWarnEscalation() == true")
	}

	exemptDef, _ := commandengine.LookupDefinition(commands.Exempt)
	if !exemptDef.IsListMembership() || exemptDef.ListMembershipList() != "exemptions" || !exemptDef.ListMembershipDirectionAdd() {
		t.Errorf("users.exempt: expected list_membership/exemptions/add, got IsListMembership=%v list=%q add=%v", exemptDef.IsListMembership(), exemptDef.ListMembershipList(), exemptDef.ListMembershipDirectionAdd())
	}
	unexemptDef, _ := commandengine.LookupDefinition(commands.Unexempt)
	if !unexemptDef.IsListMembership() || unexemptDef.ListMembershipList() != "exemptions" || unexemptDef.ListMembershipDirectionAdd() {
		t.Errorf("users.unexempt: expected list_membership/exemptions/remove, got IsListMembership=%v list=%q add=%v", unexemptDef.IsListMembership(), unexemptDef.ListMembershipList(), unexemptDef.ListMembershipDirectionAdd())
	}
	addVIPDef, _ := commandengine.LookupDefinition(commands.AddVIP)
	if !addVIPDef.IsListMembership() || addVIPDef.ListMembershipList() != "vip" || !addVIPDef.ListMembershipDirectionAdd() {
		t.Errorf("users.addvip: expected list_membership/vip/add, got IsListMembership=%v list=%q add=%v", addVIPDef.IsListMembership(), addVIPDef.ListMembershipList(), addVIPDef.ListMembershipDirectionAdd())
	}
	removeVIPDef, _ := commandengine.LookupDefinition(commands.RemoveVIP)
	if !removeVIPDef.IsListMembership() || removeVIPDef.ListMembershipList() != "vip" || removeVIPDef.ListMembershipDirectionAdd() {
		t.Errorf("users.removevip: expected list_membership/vip/remove, got IsListMembership=%v list=%q add=%v", removeVIPDef.IsListMembership(), removeVIPDef.ListMembershipList(), removeVIPDef.ListMembershipDirectionAdd())
	}
}

// TestInit_Phase4CommandsResolveThroughTheNewEngine is this task's own
// counterpart of TestInit_Phase3CommandsResolveThroughTheNewEngine above:
// settitle/cleartitle (the "custom_title" shape) and newfed/renamefed/
// joinfed/leavefed/fedinfo (the "federation_action" shape) now resolve
// through the new YAML-backed registry, each producing the same
// Route/Perm/Target the OLD hardcoded registry entry already had for it,
// so nothing downstream can tell the difference.
func TestInit_Phase4CommandsResolveThroughTheNewEngine(t *testing.T) {
	if err := commandengine.Init(filepath.Join(repoRoot(t), "config"), nil); err != nil {
		t.Fatalf("Init error = %v", err)
	}

	titleCases := []struct {
		id     commands.ID
		target commands.TargetShape
	}{
		{commands.SetTitle, commands.TargetUser},
		{commands.ClearTitle, commands.TargetUser},
	}
	for _, c := range titleCases {
		if _, ok := commandengine.LookupDefinition(c.id); !ok {
			t.Errorf("expected commands.%s to resolve through the new engine after Init", c.id)
			continue
		}
		spec, ok := commands.Get(c.id)
		if !ok {
			t.Errorf("commands.Get(%q) ok = false", c.id)
			continue
		}
		if spec.Perm != groupsettings.PermConfig {
			t.Errorf("commands.Get(%q).Perm = %d, want groupsettings.PermConfig (%d)", c.id, spec.Perm, groupsettings.PermConfig)
		}
		if spec.Target != c.target {
			t.Errorf("commands.Get(%q).Target = %v, want %v", c.id, spec.Target, c.target)
		}
		if spec.Route != commands.RouteCommand {
			t.Errorf("commands.Get(%q).Route = %v, want commands.RouteCommand", c.id, spec.Route)
		}
	}
	settitleDef, _ := commandengine.LookupDefinition(commands.SetTitle)
	if !settitleDef.IsCustomTitle() || !settitleDef.CustomTitleDirectionSet() {
		t.Errorf("users.settitle: expected custom_title/set, got IsCustomTitle=%v set=%v", settitleDef.IsCustomTitle(), settitleDef.CustomTitleDirectionSet())
	}
	cleartitleDef, _ := commandengine.LookupDefinition(commands.ClearTitle)
	if !cleartitleDef.IsCustomTitle() || cleartitleDef.CustomTitleDirectionSet() {
		t.Errorf("users.cleartitle: expected custom_title/clear, got IsCustomTitle=%v set=%v", cleartitleDef.IsCustomTitle(), cleartitleDef.CustomTitleDirectionSet())
	}

	fedCases := []struct {
		id        commands.ID
		operation string
	}{
		{commands.NewFed, "create"},
		{commands.RenameFed, "rename"},
		{commands.JoinFed, "join"},
		{commands.LeaveFed, "leave"},
		{commands.FedInfo, "info"},
	}
	for _, c := range fedCases {
		def, ok := commandengine.LookupDefinition(c.id)
		if !ok {
			t.Errorf("expected commands.%s to resolve through the new engine after Init", c.id)
			continue
		}
		if !def.IsFederationAction() {
			t.Errorf("commands.%s: expected IsFederationAction() == true", c.id)
		}
		if got := def.FederationOperation(); got != c.operation {
			t.Errorf("commands.%s: FederationOperation() = %q, want %q", c.id, got, c.operation)
		}
		spec, ok := commands.Get(c.id)
		if !ok {
			t.Errorf("commands.Get(%q) ok = false", c.id)
			continue
		}
		if spec.Perm != groupsettings.PermConfig {
			t.Errorf("commands.Get(%q).Perm = %d, want groupsettings.PermConfig (%d)", c.id, spec.Perm, groupsettings.PermConfig)
		}
		if spec.Target != commands.TargetNone {
			t.Errorf("commands.Get(%q).Target = %v, want commands.TargetNone", c.id, spec.Target)
		}
		if spec.Route != commands.RouteCommand {
			t.Errorf("commands.Get(%q).Route = %v, want commands.RouteCommand", c.id, spec.Route)
		}
	}
}

// TestInit_SchedulePostResolvesThroughTheNewEngine is this task's own
// remaining Phase 4 counterpart of TestInit_Phase4CommandsResolveThroughTheNewEngine
// above: scheduling.schedulepost (the "scheduled_post_action" shape) now
// resolves through the new YAML-backed registry, producing the same
// Route/Perm/Target the OLD hardcoded registry entry already had for it
// (groupsettings.PermConfig, TargetMessage), so nothing downstream can
// tell the difference. listposts/pausepost/resumepost/cancelpost are
// deliberately left out of this migration batch (see
// executor/scheduledpost.go's own doc comment) and must still fall back
// to the old registry.
func TestInit_SchedulePostResolvesThroughTheNewEngine(t *testing.T) {
	if err := commandengine.Init(filepath.Join(repoRoot(t), "config"), nil); err != nil {
		t.Fatalf("Init error = %v", err)
	}

	def, ok := commandengine.LookupDefinition(commands.SchedulePost)
	if !ok {
		t.Fatal("expected commands.SchedulePost to resolve through the new engine after Init")
	}
	if !def.IsScheduledPostAction() || def.ScheduledPostOperation() != "create" {
		t.Errorf("scheduling.schedulepost: expected scheduled_post_action/create, got IsScheduledPostAction=%v operation=%q", def.IsScheduledPostAction(), def.ScheduledPostOperation())
	}

	spec, ok := commands.Get(commands.SchedulePost)
	if !ok {
		t.Fatal("commands.Get(SchedulePost) ok = false")
	}
	if spec.Perm != groupsettings.PermConfig {
		t.Errorf("commands.Get(SchedulePost).Perm = %d, want groupsettings.PermConfig (%d)", spec.Perm, groupsettings.PermConfig)
	}
	if spec.Target != commands.TargetMessage {
		t.Errorf("commands.Get(SchedulePost).Target = %v, want commands.TargetMessage", spec.Target)
	}
	if spec.Route != commands.RouteCommand {
		t.Errorf("commands.Get(SchedulePost).Route = %v, want commands.RouteCommand", spec.Route)
	}

	for _, id := range []commands.ID{commands.ListPosts, commands.PausePost, commands.ResumePost, commands.CancelPost} {
		if _, ok := commandengine.LookupDefinition(id); ok {
			t.Errorf("LookupDefinition(%q) unexpectedly found a definition — not part of this migration batch", id)
		}
	}
}

// TestInit_NotesAndFiltersResolveThroughTheNewEngine is this task's own
// remaining Phase 4 counterpart: notes.savenote/notes.clearnote and
// filters.savefilter/filters.stopfilter (the "named_entry" shape) now
// resolve through the new YAML-backed registry, each producing the same
// Route/Perm/Target the OLD hardcoded registry entry already had for it.
// getnote/listnotes/listfilters/clearfilters are deliberately left out of
// this migration batch (see executor/namedentry.go's own doc comment) and
// must still fall back to the old registry.
func TestInit_NotesAndFiltersResolveThroughTheNewEngine(t *testing.T) {
	if err := commandengine.Init(filepath.Join(repoRoot(t), "config"), nil); err != nil {
		t.Fatalf("Init error = %v", err)
	}

	cases := []struct {
		id        commands.ID
		wantEntry string
		wantAdd   bool
	}{
		{commands.SaveNote, "note", true},
		{commands.ClearNote, "note", false},
		{commands.SaveFilter, "filter", true},
		{commands.StopFilter, "filter", false},
	}
	for _, c := range cases {
		def, ok := commandengine.LookupDefinition(c.id)
		if !ok {
			t.Errorf("expected commands.%s to resolve through the new engine after Init", c.id)
			continue
		}
		if !def.IsNamedEntry() {
			t.Errorf("commands.%s: expected IsNamedEntry() == true", c.id)
		}
		if got := def.NamedEntryType(); got != c.wantEntry {
			t.Errorf("commands.%s: NamedEntryType() = %q, want %q", c.id, got, c.wantEntry)
		}
		if got := def.NamedEntryDirectionAdd(); got != c.wantAdd {
			t.Errorf("commands.%s: NamedEntryDirectionAdd() = %v, want %v", c.id, got, c.wantAdd)
		}

		spec, ok := commands.Get(c.id)
		if !ok {
			t.Errorf("commands.Get(%q) ok = false", c.id)
			continue
		}
		if spec.Perm != groupsettings.PermConfig {
			t.Errorf("commands.Get(%q).Perm = %d, want groupsettings.PermConfig (%d)", c.id, spec.Perm, groupsettings.PermConfig)
		}
		if spec.Target != commands.TargetNone {
			t.Errorf("commands.Get(%q).Target = %v, want commands.TargetNone", c.id, spec.Target)
		}
		if spec.Route != commands.RouteCommand {
			t.Errorf("commands.Get(%q).Route = %v, want commands.RouteCommand", c.id, spec.Route)
		}
	}

	for _, id := range []commands.ID{commands.GetNote, commands.ListNotes, commands.ListFilters, commands.ClearFilters} {
		if _, ok := commandengine.LookupDefinition(id); ok {
			t.Errorf("LookupDefinition(%q) unexpectedly found a definition — not part of this migration batch", id)
		}
	}
}

// TestInit_AllowListsResolveThroughTheNewEngine is this task's own
// counterpart of TestInit_NotesAndFiltersResolveThroughTheNewEngine
// above: moderation.allowmention/moderation.unallowmention/
// moderation.allowlink/moderation.unallowlink (a THIRD named_entry
// family, entry "mention"/"domain") now resolve through the new
// YAML-backed registry, each producing the same Route/Perm/Target the OLD
// hardcoded registry entry already had for it
// (groupsettings.PermManageLocks, TargetNone — a different permission
// tier from notes/filters' own PermConfig, preserved byte-identically
// from shared/commands/commands.go's OLD registry entries).
func TestInit_AllowListsResolveThroughTheNewEngine(t *testing.T) {
	if err := commandengine.Init(filepath.Join(repoRoot(t), "config"), nil); err != nil {
		t.Fatalf("Init error = %v", err)
	}

	cases := []struct {
		id        commands.ID
		wantEntry string
		wantAdd   bool
	}{
		{commands.AllowMention, "mention", true},
		{commands.UnallowMention, "mention", false},
		{commands.AllowLink, "domain", true},
		{commands.UnallowLink, "domain", false},
	}
	for _, c := range cases {
		def, ok := commandengine.LookupDefinition(c.id)
		if !ok {
			t.Errorf("expected commands.%s to resolve through the new engine after Init", c.id)
			continue
		}
		if !def.IsNamedEntry() {
			t.Errorf("commands.%s: expected IsNamedEntry() == true", c.id)
		}
		if got := def.NamedEntryType(); got != c.wantEntry {
			t.Errorf("commands.%s: NamedEntryType() = %q, want %q", c.id, got, c.wantEntry)
		}
		if got := def.NamedEntryDirectionAdd(); got != c.wantAdd {
			t.Errorf("commands.%s: NamedEntryDirectionAdd() = %v, want %v", c.id, got, c.wantAdd)
		}

		spec, ok := commands.Get(c.id)
		if !ok {
			t.Errorf("commands.Get(%q) ok = false", c.id)
			continue
		}
		if spec.Perm != groupsettings.PermManageLocks {
			t.Errorf("commands.Get(%q).Perm = %d, want groupsettings.PermManageLocks (%d)", c.id, spec.Perm, groupsettings.PermManageLocks)
		}
		if spec.Target != commands.TargetNone {
			t.Errorf("commands.Get(%q).Target = %v, want commands.TargetNone", c.id, spec.Target)
		}
		if spec.Route != commands.RouteCommand {
			t.Errorf("commands.Get(%q).Route = %v, want commands.RouteCommand", c.id, spec.Route)
		}
	}
}

// TestInit_MissingConfigDirFallsBackEntirely proves the fail-closed
// contract end to end: an Init pointed at a directory that doesn't exist
// must not break ban either — it should simply behave as if the new
// engine were never wired in at all.
func TestInit_MissingConfigDirFallsBackEntirely(t *testing.T) {
	if err := commandengine.Init(filepath.Join(t.TempDir(), "does-not-exist"), nil); err == nil {
		t.Fatal("expected an error for a missing config root")
	}
	if _, ok := commandengine.LookupDefinition(commands.Ban); ok {
		t.Fatal("a failed Init must not leave a stale definition behind")
	}
	spec, ok := commands.Get(commands.Ban)
	if !ok || spec.Perm != groupsettings.PermBan {
		t.Fatalf("commands.Get(Ban) must still answer from the old registry when the new one has nothing loaded, got %+v, %v", spec, ok)
	}
}
