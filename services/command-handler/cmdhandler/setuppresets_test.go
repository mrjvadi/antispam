package cmdhandler

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestMain loads the real config/profiles/setup/*.yaml catalog once
// before any test in this package runs — the same thing handler.go's New
// always does in production before a single /setup command can execute.
// Without this, applySetupPreset("programming"/"ai"/"education"/"gaming")
// would only ever see setupDefaultProfiles' built-in "chat" fail-open
// fallback (2026-08-29: profiles moved from a compile-time Go literal to
// a YAML catalog loaded from disk, so a plain `var setupProfiles =
// defaultSetupProfiles` at package init no longer carries every category
// the way the old literal did). Tests that specifically exercise the
// fail-open fallback (setupprofiles_test.go) already set up and tear
// down their own fixture state explicitly, so they're unaffected by
// whatever TestMain establishes here.
func TestMain(m *testing.M) {
	dir, err := os.Getwd()
	if err == nil {
		for {
			if _, statErr := os.Stat(filepath.Join(dir, "go.work")); statErr == nil {
				_ = loadSetupProfiles(filepath.Join(dir, "config"))
				break
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	os.Exit(m.Run())
}

// TestApplySetupPreset_PlainCategoryMatchesChat pins that "" (plain
// "/setup"/"نصب", no category) applies EXACTLY the same profile as the
// explicit "chat" category — this project's original, single-profile
// default must stay reachable byte-for-byte once presets exist.
func TestApplySetupPreset_PlainCategoryMatchesChat(t *testing.T) {
	var plain, chat groupsettings.Settings
	applySetupPreset("", &plain)
	applySetupPreset("chat", &chat)

	if plain.BlockForwarded != chat.BlockForwarded ||
		plain.BlockFiles != chat.BlockFiles ||
		plain.BlockTelegramService != chat.BlockTelegramService ||
		plain.BlockUnknownBots != chat.BlockUnknownBots ||
		plain.BlockBotAdder != chat.BlockBotAdder ||
		plain.BlockPublicCommands != chat.BlockPublicCommands ||
		plain.WelcomeEnabled != chat.WelcomeEnabled {
		t.Fatalf("plain preset %+v does not match chat preset %+v", plain, chat)
	}
	if plain.MaxLinksAllowed == nil || *plain.MaxLinksAllowed != 0 {
		t.Errorf("plain preset: MaxLinksAllowed = %v, want pointer to 0", plain.MaxLinksAllowed)
	}
	if !plain.BlockFiles || !plain.BlockForwarded {
		t.Errorf("plain preset must lock files and forwards (the original default), got %+v", plain)
	}
}

// TestApplySetupPreset_ProgrammingOpensLinksAndFiles is the concrete case
// the whole feature exists for: a coding group must not have its own
// docs/repo links or code-sharing files blocked by the generic default.
func TestApplySetupPreset_ProgrammingOpensLinksAndFiles(t *testing.T) {
	var s groupsettings.Settings
	applySetupPreset("programming", &s)
	if s.BlockFiles {
		t.Error("programming preset must leave files open")
	}
	if s.MaxLinksAllowed != nil {
		t.Errorf("programming preset must leave links unlimited, got MaxLinksAllowed=%v", *s.MaxLinksAllowed)
	}
	if !s.BlockForwarded {
		t.Error("programming preset should still lock forwards")
	}
}

// TestApplySetupPreset_EducationAllowsForwards is the one category that
// deliberately leaves forwards unlocked (sharing material from elsewhere).
func TestApplySetupPreset_EducationAllowsForwards(t *testing.T) {
	var s groupsettings.Settings
	applySetupPreset("education", &s)
	if s.BlockForwarded {
		t.Error("education preset must leave forwards unlocked")
	}
	if s.BlockFiles {
		t.Error("education preset must leave files open")
	}
}

// TestApplySetupPreset_GamingLocksLinksButOpensFiles.
func TestApplySetupPreset_GamingLocksLinksButOpensFiles(t *testing.T) {
	var s groupsettings.Settings
	applySetupPreset("gaming", &s)
	if s.MaxLinksAllowed == nil || *s.MaxLinksAllowed != 0 {
		t.Error("gaming preset must still lock links (spam/scam risk)")
	}
	if s.BlockFiles {
		t.Error("gaming preset must leave files open (clips/screenshots)")
	}
}

// TestApplySetupPreset_WritesPolicySpecs proves every preset writes real
// groupsettings.Settings.Policies entries via the same PolicyKeyForToggle
// mapping lockmode.go's own handleLockModeCommand uses, instead of only
// touching the boolean Block* gate — found missing 2026-08-28, the same
// "capability built, real config path skipped" pattern this project has
// hit and fixed elsewhere this session.
func TestApplySetupPreset_WritesPolicySpecs(t *testing.T) {
	var s groupsettings.Settings
	applySetupPreset("", &s)
	fwdKey, ok := PolicyKeyForToggle("fwd")
	if !ok {
		t.Fatal("PolicyKeyForToggle(fwd) unexpectedly not found")
	}
	spec, ok := s.Policies[fwdKey]
	if !ok || !spec.Enabled || spec.Action != models.PolicyActionDeleteOnly || !spec.Delete {
		t.Errorf("plain preset: Policies[%q] = %+v, ok=%v, want Enabled+DeleteOnly+Delete", fwdKey, spec, ok)
	}

	linkKey, _ := PolicyKeyForToggle("link")
	filesKey, _ := PolicyKeyForToggle("files")
	var dev groupsettings.Settings
	applySetupPreset("programming", &dev)
	if _, ok := dev.Policies[linkKey]; ok {
		t.Errorf("programming preset must NOT set a policy for the link lock (it's open), got %+v", dev.Policies[linkKey])
	}
	if _, ok := dev.Policies[filesKey]; ok {
		t.Errorf("programming preset must NOT set a policy for the files lock (it's open), got %+v", dev.Policies[filesKey])
	}
	if _, ok := dev.Policies[fwdKey]; !ok {
		t.Error("programming preset must still set a policy for the forward lock")
	}
}

// TestSetupPresetLabelKeyFor_PlainCategoryHasNoLabel pins a subtle
// distinction the 2026-08-29 table-consolidation refactor had to
// preserve: "" and "chat" apply the IDENTICAL lock profile
// (setupProfileFor falls both back to the "chat" entry), but only
// "chat" gets a "«گروه چت عمومی» اعمال شد" label line in the
// confirmation — bare "/setup" keeps this project's original,
// label-free confirmation text exactly.
func TestSetupPresetLabelKeyFor_PlainCategoryHasNoLabel(t *testing.T) {
	if _, ok := setupPresetLabelKeyFor(""); ok {
		t.Error(`setupPresetLabelKeyFor("") should have no label, matching plain /setup's original text`)
	}
	if _, ok := setupPresetLabelKeyFor("chat"); !ok {
		t.Error(`setupPresetLabelKeyFor("chat") should have a label`)
	}

	var plain, chat groupsettings.Settings
	applySetupPreset("", &plain)
	applySetupPreset("chat", &chat)
	if plain.BlockForwarded != chat.BlockForwarded || plain.BlockFiles != chat.BlockFiles {
		t.Errorf(`"" and "chat" must still apply the identical lock profile: %+v vs %+v`, plain, chat)
	}
}

func TestSetupPresetCommands_EveryIDHasAKnownCategory(t *testing.T) {
	for id, category := range setupPresetCommands {
		if category != "" {
			if _, ok := setupPresetLabelKeyFor(category); !ok {
				t.Errorf("setupPresetCommands[%v] = %q has no matching setupProfiles entry", id, category)
			}
		}
	}
}

// TestReinstallPresetCommands_EveryIDHasAKnownCategory mirrors the setup
// version above — "نصب مجدد" (2026-08-29) reuses the exact same category
// catalog, just routed with force=true.
func TestReinstallPresetCommands_EveryIDHasAKnownCategory(t *testing.T) {
	for id, category := range reinstallPresetCommands {
		if category != "" {
			if _, ok := setupPresetLabelKeyFor(category); !ok {
				t.Errorf("reinstallPresetCommands[%v] = %q has no matching setupProfiles entry", id, category)
			}
		}
	}
}

// TestReinstallPresetCommands_SameCategorySetAsSetup proves "نصب مجدد"
// never drifts from "نصب" — every category setup offers must also be
// reachable via reinstall, and vice versa, since they're meant to be the
// exact same profile catalog with a different force flag.
func TestReinstallPresetCommands_SameCategorySetAsSetup(t *testing.T) {
	setupCategories := make(map[string]bool, len(setupPresetCommands))
	for _, category := range setupPresetCommands {
		setupCategories[category] = true
	}
	reinstallCategories := make(map[string]bool, len(reinstallPresetCommands))
	for _, category := range reinstallPresetCommands {
		reinstallCategories[category] = true
	}
	if len(setupCategories) != len(reinstallCategories) {
		t.Fatalf("setup has %d distinct categories, reinstall has %d: %v vs %v",
			len(setupCategories), len(reinstallCategories), setupCategories, reinstallCategories)
	}
	for category := range setupCategories {
		if !reinstallCategories[category] {
			t.Errorf("category %q is reachable via /setup but not /reinstall", category)
		}
	}
}
