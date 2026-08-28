package validator_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commandengine/validator"
	"gopkg.in/yaml.v3"
)

// repoRoot walks up from this test file's package directory to find
// config/schemas/command.schema.json — this package has no fixture data
// of its own, it validates against the SAME real schema the running
// binary loads (config/schemas/*.json at the repo root), matching the
// plan's own requirement that the real ban.yaml load and validate
// cleanly against it.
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

func compileCommandSchema(t *testing.T) *validator.Validator {
	t.Helper()
	schemaPath := filepath.Join(repoRoot(t), "config", "schemas", "command.schema.json")
	v, err := validator.Compile(schemaPath)
	if err != nil {
		t.Fatalf("Compile(%s) error = %v", schemaPath, err)
	}
	return v
}

func TestValidate_RealBanYAMLLoadsCleanly(t *testing.T) {
	v := compileCommandSchema(t)
	banPath := filepath.Join(repoRoot(t), "config", "commands", "moderation", "ban.yaml")
	raw, err := os.ReadFile(banPath)
	if err != nil {
		t.Fatalf("read %s: %v", banPath, err)
	}
	var doc any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if err := v.Validate(doc); err != nil {
		t.Fatalf("the real ban.yaml must validate cleanly against command.schema.json, got: %v", err)
	}
}

// TestValidate_EveryRealCommandYAMLLoadsCleanly is the schema-compatibility
// proof this task's own extension to command.schema.json (execution.kind
// / execution.settings_toggle, both purely additive/optional fields) is
// required to satisfy: EVERY already-migrated command file (ban, plus
// Phase 1's mute/kick/promote/demote/unban/unmute) still validates
// cleanly, alongside the two new "settings_toggle"-kind files this task
// adds (lock, unlock). A single hardcoded list here (not a directory
// walk) is deliberate — a new file silently NOT being covered by this
// test would defeat its whole purpose.
func TestValidate_EveryRealCommandYAMLLoadsCleanly(t *testing.T) {
	v := compileCommandSchema(t)
	names := []string{
		"ban.yaml", "mute.yaml", "kick.yaml", "promote.yaml",
		"demote.yaml", "unban.yaml", "unmute.yaml",
		"lock.yaml", "unlock.yaml", "warn.yaml",
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(repoRoot(t), "config", "commands", "moderation", name)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			var doc any
			if err := yaml.Unmarshal(raw, &doc); err != nil {
				t.Fatalf("yaml.Unmarshal: %v", err)
			}
			if err := v.Validate(doc); err != nil {
				t.Fatalf("%s must validate cleanly against command.schema.json, got: %v", name, err)
			}
		})
	}
}

// TestValidate_Phase3And4CommandYAMLLoadsCleanly is
// TestValidate_EveryRealCommandYAMLLoadsCleanly's counterpart for the
// files that don't live under config/commands/moderation — Phase 3's
// config/commands/users/{exempt,unexempt,addvip,removevip}.yaml
// ("list_membership") plus this task's (Phase 4) own
// config/commands/users/{settitle,cleartitle}.yaml ("custom_title") and
// config/commands/federation/{newfed,renamefed,joinfed,leavefed,
// fedinfo}.yaml ("federation_action") — proving the schema's own additive
// extension for these two new kinds didn't break anything and that every
// real file in this migration batch validates.
func TestValidate_Phase3And4CommandYAMLLoadsCleanly(t *testing.T) {
	v := compileCommandSchema(t)
	cases := []struct {
		dir  string
		name string
	}{
		{"users", "exempt.yaml"},
		{"users", "unexempt.yaml"},
		{"users", "addvip.yaml"},
		{"users", "removevip.yaml"},
		{"users", "settitle.yaml"},
		{"users", "cleartitle.yaml"},
		{"federation", "newfed.yaml"},
		{"federation", "renamefed.yaml"},
		{"federation", "joinfed.yaml"},
		{"federation", "leavefed.yaml"},
		{"federation", "fedinfo.yaml"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(repoRoot(t), "config", "commands", c.dir, c.name)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			var doc any
			if err := yaml.Unmarshal(raw, &doc); err != nil {
				t.Fatalf("yaml.Unmarshal: %v", err)
			}
			if err := v.Validate(doc); err != nil {
				t.Fatalf("%s must validate cleanly against command.schema.json, got: %v", c.name, err)
			}
		})
	}
}

// TestValidate_CustomTitleRequiresItsOwnBlock and
// TestValidate_FederationActionRequiresItsOwnBlock prove the two if/then
// conditionals this task added actually enforce something — mirrors
// TestValidate_SettingsToggleRequiresItsOwnBlock above exactly.
func TestValidate_CustomTitleRequiresItsOwnBlock(t *testing.T) {
	v := compileCommandSchema(t)

	missingBlock := `
id: users.settitle
version: 1
command: {name: settitle}
permission: {required: [users.settitle]}
target: {types: [user]}
execution: {action: SET_USER_TITLE, kind: custom_title}
messages: {success: cmd.settitle_confirm}
audit: {event: TITLE_SET}
`
	var doc any
	if err := yaml.Unmarshal([]byte(missingBlock), &doc); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if err := v.Validate(doc); err == nil {
		t.Fatal("expected schema validation to reject kind: custom_title with no custom_title block")
	}

	withBlock := `
id: users.settitle
version: 1
command: {name: settitle}
permission: {required: [users.settitle]}
target: {types: [user]}
execution: {action: SET_USER_TITLE, kind: custom_title, custom_title: {direction: set}}
messages: {success: cmd.settitle_confirm}
audit: {event: TITLE_SET}
`
	if err := yaml.Unmarshal([]byte(withBlock), &doc); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if err := v.Validate(doc); err != nil {
		t.Fatalf("expected a custom_title document with its own block to validate cleanly, got: %v", err)
	}
}

func TestValidate_FederationActionRequiresItsOwnBlock(t *testing.T) {
	v := compileCommandSchema(t)

	missingBlock := `
id: federation.newfed
version: 1
command: {name: newfed}
permission: {required: [federation.newfed]}
target: {types: [none]}
execution: {action: CREATE_FEDERATION, kind: federation_action}
messages: {success: cmd.newfed_done}
audit: {event: FEDERATION_CREATED}
`
	var doc any
	if err := yaml.Unmarshal([]byte(missingBlock), &doc); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if err := v.Validate(doc); err == nil {
		t.Fatal("expected schema validation to reject kind: federation_action with no federation_action block")
	}

	withBlock := `
id: federation.newfed
version: 1
command: {name: newfed}
permission: {required: [federation.newfed]}
target: {types: [none]}
execution: {action: CREATE_FEDERATION, kind: federation_action, federation_action: {operation: create}}
messages: {success: cmd.newfed_done}
audit: {event: FEDERATION_CREATED}
`
	if err := yaml.Unmarshal([]byte(withBlock), &doc); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if err := v.Validate(doc); err != nil {
		t.Fatalf("expected a federation_action document with its own block to validate cleanly, got: %v", err)
	}
}

// TestValidate_SettingsToggleRequiresItsOwnBlock proves the if/then this
// task added actually enforces something: a document declaring
// kind: settings_toggle without the required settings_toggle block must
// be rejected, and one that supplies it must pass.
func TestValidate_SettingsToggleRequiresItsOwnBlock(t *testing.T) {
	v := compileCommandSchema(t)

	missingBlock := `
id: moderation.lock
version: 1
command: {name: lock}
permission: {required: [moderation.lock]}
target: {types: [none]}
execution: {action: LOCK_GROUP, kind: settings_toggle}
messages: {success: cmd.mod_lock_done}
audit: {event: GROUP_LOCKED}
`
	var doc any
	if err := yaml.Unmarshal([]byte(missingBlock), &doc); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if err := v.Validate(doc); err == nil {
		t.Fatal("expected schema validation to reject kind: settings_toggle with no settings_toggle block")
	}

	withBlock := `
id: moderation.lock
version: 1
command: {name: lock}
permission: {required: [moderation.lock]}
target: {types: [none]}
execution: {action: LOCK_GROUP, kind: settings_toggle, settings_toggle: {direction: lock, supports_mode: true}}
messages: {success: cmd.mod_lock_done}
audit: {event: GROUP_LOCKED}
`
	if err := yaml.Unmarshal([]byte(withBlock), &doc); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if err := v.Validate(doc); err != nil {
		t.Fatalf("expected a settings_toggle document with its own block to validate cleanly, got: %v", err)
	}
}

func TestValidate_MalformedDocumentIsRejected(t *testing.T) {
	v := compileCommandSchema(t)

	tests := map[string]string{
		"missing required id": `
version: 1
command: {name: ban}
permission: {required: [moderation.ban]}
target: {types: [user]}
execution: {action: BAN_USER}
messages: {success: cmd.mod_ban_done}
audit: {event: USER_BANNED}
`,
		"wrong type for version": `
id: moderation.ban
version: "not-a-number"
command: {name: ban}
permission: {required: [moderation.ban]}
target: {types: [user]}
execution: {action: BAN_USER}
messages: {success: cmd.mod_ban_done}
audit: {event: USER_BANNED}
`,
		"unknown top-level field rejected (additionalProperties: false)": `
id: moderation.ban
version: 1
command: {name: ban}
permission: {required: [moderation.ban]}
target: {types: [user]}
execution: {action: BAN_USER}
messages: {success: cmd.mod_ban_done}
audit: {event: USER_BANNED}
this_field_does_not_exist: true
`,
		"invalid target type enum value": `
id: moderation.ban
version: 1
command: {name: ban}
permission: {required: [moderation.ban]}
target: {types: [not_a_real_type]}
execution: {action: BAN_USER}
messages: {success: cmd.mod_ban_done}
audit: {event: USER_BANNED}
`,
	}

	for name, doc := range tests {
		t.Run(name, func(t *testing.T) {
			var decoded any
			if err := yaml.Unmarshal([]byte(doc), &decoded); err != nil {
				t.Fatalf("yaml.Unmarshal fixture: %v", err)
			}
			if err := v.Validate(decoded); err == nil {
				t.Fatalf("expected schema validation to reject this document, but it passed")
			}
		})
	}
}

func TestCompile_MissingSchemaFileErrors(t *testing.T) {
	if _, err := validator.Compile(filepath.Join(t.TempDir(), "does-not-exist.json")); err == nil {
		t.Fatal("expected an error compiling a nonexistent schema file")
	}
}
