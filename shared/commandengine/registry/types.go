package registry

import "github.com/mrjvadi/antispamV2/shared/commandengine/parser"

// Definition is the decoded, validated shape of one
// config/commands/**/*.yaml file — see config/schemas/command.schema.json
// for the authoritative shape this must stay in sync with (Load validates
// every file against that schema before ever decoding into this struct,
// so a field mismatch between the two would show up as either a schema
// rejection or a silently-zero Go field, not a panic).
type Definition struct {
	ID       string `yaml:"id"`
	LegacyID string `yaml:"legacy_id"`
	Version  int    `yaml:"version"`

	Command struct {
		Name    string   `yaml:"name"`
		Aliases []string `yaml:"aliases"`
	} `yaml:"command"`

	Permission struct {
		Required []string `yaml:"required"`
	} `yaml:"permission"`

	Target struct {
		Required bool     `yaml:"required"`
		Types    []string `yaml:"types"`
	} `yaml:"target"`

	// Arguments is typed directly as []parser.ArgSpec (not a local type
	// registry re-declares) — parser owns the argument-type vocabulary,
	// registry only decodes YAML into it. See parser.ArgSpec's own doc
	// comment for why the dependency points this direction.
	Arguments []parser.ArgSpec `yaml:"arguments"`

	Policy struct {
		ProtectedTargets []string `yaml:"protected_targets"`
	} `yaml:"policy"`

	Execution struct {
		Action string `yaml:"action"`
		// Kind discriminates between the Phase 0/1 "plain ActionType"
		// shape (empty, or explicitly "action") — resolveTarget ->
		// isProtectedTarget -> build models.ActionRequest -> publish ->
		// confirm -> audit, everything Execute (executor.go) implements —
		// and lock/unlock's genuinely different "settings_toggle" shape,
		// which never resolves a user target and mutates
		// groupsettings.Settings/Policies directly instead of publishing
		// an ActionRequest for a per-user action. See
		// shared/commandengine/executor/lock.go's own doc comment for the
		// full shape this exists to preserve, and command.schema.json's
		// own doc comment on this field for why it's an additive,
		// backward-compatible schema change (every already-migrated
		// command simply omits it).
		Kind string `yaml:"kind"`
		// SettingsToggle is populated (and only meaningful) when Kind ==
		// "settings_toggle" — see Definition.IsSettingsToggle,
		// Definition.LockDirectionLocked, Definition.SupportsLockMode
		// (registry/symbols.go) and executor.ExecuteLock.
		SettingsToggle struct {
			// Direction is "lock" (enabling a named lock turns it ON,
			// e.g. "قفل لینک") or "unlock" (turns it OFF, "باز لینک").
			// Mirrors handler.go's own `action == models.ActionLockGroup`
			// direction check.
			Direction string `yaml:"direction"`
			// SupportsMode reports whether a trailing mode word
			// (اخطار/سکوت/مسدود/...) may follow the lock name — true only
			// for lock.yaml (unlock.yaml never parses one: "باز کردن
			// لینک اخطار" would be contradictory, matching handler.go's
			// own `if action == models.ActionLockGroup` gate around
			// splitLockMode).
			SupportsMode bool `yaml:"supports_mode"`
		} `yaml:"settings_toggle"`
		// ListMembership is populated (and only meaningful) when Kind ==
		// "list_membership" — see Definition.IsListMembership,
		// Definition.ListMembershipList, Definition.ListMembershipDirectionAdd
		// (registry/symbols.go) and executor.ExecuteListMembership.
		// Exempt/unexempt/addvip/removevip's shape: a resolved user target
		// added to or removed from a named groupsettings.Settings list, with
		// no protected-target policy and no models.ActionRequest publish.
		// Addfedadmin/removefedadmin reuse the exact same shape one scope
		// up: a resolved user target added to or removed from the CALLING
		// GROUP'S FEDERATION's admin roster (a pgstore write, gated by
		// requireFederationAdmin) instead of a groupsettings list — see
		// command.schema.json's own doc comment on this field for the full
		// rationale.
		ListMembership struct {
			// List names which list this command mutates — "exemptions"
			// (groupsettings.Settings.Exemptions) or "vip"
			// (groupsettings.Settings.VIPs), both group-scoped, or
			// "fedadmins" (pgstore's federation_admins roster,
			// federation-scoped, gated by requireFederationAdmin instead
			// of a groupsettings write) — see command.schema.json's own
			// doc comment on this field.
			List string `yaml:"list"`
			// Direction is "add" (exempt.yaml/addvip.yaml/
			// addfedadmin.yaml) or "remove" (unexempt.yaml/
			// removevip.yaml/removefedadmin.yaml).
			Direction string `yaml:"direction"`
		} `yaml:"list_membership"`
		// CustomTitle is populated (and only meaningful) when Kind ==
		// "custom_title" -- see Definition.IsCustomTitle,
		// Definition.CustomTitleDirectionSet (registry/symbols.go) and
		// executor.ExecuteCustomTitle. settitle/cleartitle's shape: delegate
		// entirely to the real, unmodified cmdhandler.handleSetTitleCommand/
		// handleClearTitleCommand (which do their own target resolution
		// internally, exactly like list_membership's HandleExempt/HandleVIP)
		// -- no protected-target policy (mayTitleTarget is settitle's own,
		// differently-shaped authority check) and no models.ActionRequest
		// publish for the title mutation itself.
		CustomTitle struct {
			// Direction is "set" (settitle.yaml, may also read back the
			// current title when no new text is given) or "clear"
			// (cleartitle.yaml).
			Direction string `yaml:"direction"`
		} `yaml:"custom_title"`
		// FederationAction is populated (and only meaningful) when Kind ==
		// "federation_action" -- see Definition.IsFederationAction,
		// Definition.FederationOperation (registry/symbols.go) and
		// executor.ExecuteFederation. newfed/renamefed/joinfed/leavefed/
		// fedinfo's shape: no user target at all (TargetNone), each
		// delegating entirely to its own real, unmodified cmdhandler
		// function (handleNewFedCommand et al.) -- fedadmins/fedbans/
		// addfedadmin/removefedadmin/fban/unfban are deliberately NOT part
		// of this kind (left for a future pass, see federation.go's own
		// doc comment).
		FederationAction struct {
			// Operation selects which real cmdhandler function this command
			// delegates to: "create" (newfed.yaml), "rename"
			// (renamefed.yaml), "join" (joinfed.yaml), "leave"
			// (leavefed.yaml), or "info" (fedinfo.yaml).
			Operation string `yaml:"operation"`
		} `yaml:"federation_action"`
		// ScheduledPostAction is populated (and only meaningful) when Kind
		// == "scheduled_post_action" -- see Definition.IsScheduledPostAction,
		// Definition.ScheduledPostOperation (registry/symbols.go) and
		// executor.ExecuteScheduledPost. schedulepost's shape: acts on a
		// specific message (TargetMessage -- the replied-to message's
		// photo/caption, never a resolved user) and delegates entirely to
		// the real, unmodified cmdhandler.handleSchedulePostCommand.
		// listposts/pausepost/resumepost/cancelpost are DELIBERATELY NOT
		// part of this kind (Phase 4, this task's own triage): each is a
		// read-only listing or an id-keyed status mutation (parses a
		// numeric post id out of Args, confirms group ownership via
		// resolveOwnedPost) with no declarative-metadata benefit -- the
		// same reasoning that left /warns and allowlists.go's commands
		// unmigrated in earlier phases. See executor/scheduledpost.go's own
		// doc comment for the full triage.
		ScheduledPostAction struct {
			// Operation selects which real cmdhandler function this
			// command delegates to. Only "create" (schedulepost.yaml) is
			// implemented today; extend this enum (and
			// command.schema.json's matching one) one value at a time only
			// if list/pause/resume/cancel are ever genuinely migrated
			// later, never speculatively ahead of a real YAML file that
			// uses the new value.
			Operation string `yaml:"operation"`
		} `yaml:"scheduled_post_action"`
		// NamedEntry is populated (and only meaningful) when Kind ==
		// "named_entry" -- see Definition.IsNamedEntry,
		// Definition.NamedEntryType, Definition.NamedEntryDirectionAdd
		// (registry/symbols.go) and executor.ExecuteNamedEntry.
		// notes.savenote/notes.clearnote/filters.savefilter/
		// filters.stopfilter's shape: a group-scoped, string-keyed (an
		// arbitrary trigger word, never a resolved user id) named-entry
		// mutation, no protected-target policy and no models.ActionRequest
		// publish -- see command.schema.json's own doc comment on this
		// field for why this is its own kind rather than an extension of
		// list_membership (whose "list" is always a resolved USER added to
		// or removed from a settings list, a materially different key
		// shape). getnote/listnotes/listfilters/clearfilters are
		// deliberately NOT part of this kind -- see
		// executor/namedentry.go's own doc comment for the full triage.
		NamedEntry struct {
			// Entry names which named-entry family this command mutates --
			// "note" (savenote.yaml/clearnote.yaml) or "filter"
			// (savefilter.yaml/stopfilter.yaml).
			Entry string `yaml:"entry"`
			// Direction is "add" (savenote.yaml/savefilter.yaml) or
			// "remove" (clearnote.yaml/stopfilter.yaml).
			Direction string `yaml:"direction"`
		} `yaml:"named_entry"`
		// FederationBanAction is populated (and only meaningful) when
		// Kind == "federation_ban_action" -- see
		// Definition.IsFederationBanAction,
		// Definition.FederationBanOperation (registry/symbols.go) and
		// executor.ExecuteFederationBan. fban/unfban's shape: unlike
		// federation_action's TargetNone commands, these resolve a real user
		// target (target.types: user/reply/id, same as ban.yaml) but
		// delegate entirely to their own real, unmodified cmdhandler
		// function (handleFBanCommand/handleUnFBanCommand), which does its
		// own requireFederationAdmin gate, fbanFanoutWarnThreshold size
		// check, pgstore.FBan/UnFBan record, and per-group
		// models.ActionBan/ActionUnban fan-out internally --
		// fedadmins/fedbans/addfedadmin/removefedadmin are deliberately NOT
		// part of this kind, see executor/federationban.go's own doc comment.
		FederationBanAction struct {
			// Operation selects which real cmdhandler function this
			// definition delegates to: "ban" (fban.yaml) or "unban"
			// (unfban.yaml).
			Operation string `yaml:"operation"`
		} `yaml:"federation_ban_action"`
	} `yaml:"execution"`

	Messages struct {
		Success          string `yaml:"success"`
		PermissionDenied string `yaml:"permission_denied"`
		TargetNotFound   string `yaml:"target_not_found"`
	} `yaml:"messages"`

	Audit struct {
		Event string `yaml:"event"`
	} `yaml:"audit"`

	Simulation struct {
		Enabled bool `yaml:"enabled"`
	} `yaml:"simulation"`

	// SourcePath is set by Load, not decoded from YAML — kept for error
	// messages and tests.
	SourcePath string `yaml:"-"`
}
