// symbols.go holds the small, explicit translation tables between a YAML
// command definition's symbolic names (permission.required,
// execution.action, target.types) and this codebase's real Go constants
// (groupsettings.PermXxx, models.ActionType, commands.TargetShape).
//
// Deliberately plain Go maps, not a second config file: these are
// load-bearing identifiers a typo in would silently misroute a live
// moderation action (e.g. mapping "moderation.ban" to PermMute), so they
// get the same compile-time checking as every other permission bit this
// project already Consults via named methods rather than a bare bitmask
// (see groupsettings' own "no generic is_admin check" convention).
package registry

import (
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// permissionSymbols maps a YAML definition's permission.required[0]
// (Phase 0 only ever has one entry) to the groupsettings capability bit
// shared/commands' old hardcoded registry already used for the same
// command — extend this table as later phases migrate more commands, one
// entry at a time, never by inventing a new bit here.
//
// Phase 1 (mute/kick/promote/demote/unban/unmute) additions below were
// each cross-checked against shared/commands/commands.go's own OLD
// registry entry for the same ID, not guessed:
//   - kick/unban: {Perm: groupsettings.PermBan} — same tier as ban itself
//     (kicking/unbanning someone requires the same capability as banning
//     them; there is no separate "kick" bit).
//   - mute/unmute: {Perm: groupsettings.PermMute}.
//   - promote/demote: {Perm: groupsettings.PermManageAdmins}.
//
// This-task additions (lock/unlock, the "settings_toggle" migration):
//   - lock/unlock: {Perm: groupsettings.PermConfig} — cross-checked
//     against shared/commands/commands.go's own OLD registry entries
//     ({ID: Lock, ..., Perm: groupsettings.PermConfig},
//     {ID: Unlock, ..., Perm: groupsettings.PermConfig}), NOT PermBan —
//     locking/unlocking a setting is a config change, not a moderation
//     action against a person.
var permissionSymbols = map[string]int{
	"moderation.ban":     groupsettings.PermBan,
	"moderation.kick":    groupsettings.PermBan,
	"moderation.mute":    groupsettings.PermMute,
	"moderation.promote": groupsettings.PermManageAdmins,
	"moderation.demote":  groupsettings.PermManageAdmins,
	"moderation.unban":   groupsettings.PermBan,
	"moderation.unmute":  groupsettings.PermMute,
	"moderation.lock":    groupsettings.PermConfig,
	"moderation.unlock":  groupsettings.PermConfig,
	// This task's additions:
	//   - warn: {Perm: groupsettings.PermWarn} — cross-checked against
	//     shared/commands/commands.go's own OLD registry entry
	//     ({ID: Warn, Perm: groupsettings.PermWarn}).
	"moderation.warn": groupsettings.PermWarn,
	// exempt/unexempt/addvip/removevip (users.* command ids, this task):
	// {Perm: groupsettings.PermConfig} — cross-checked against
	// shared/commands/commands.go's own OLD registry entries (all four:
	// {..., Perm: groupsettings.PermConfig}), NOT a moderation-tier bit:
	// granting/revoking trust-list membership is a config change, matching
	// lock/unlock's own reasoning above. Named "users.*" (not
	// "moderation.*") to mirror each command's own namespaced id
	// (users.exempt/users.unexempt/users.addvip/users.removevip) exactly,
	// same convention ban.yaml/lock.yaml already established.
	"users.exempt":    groupsettings.PermConfig,
	"users.unexempt":  groupsettings.PermConfig,
	"users.addvip":    groupsettings.PermConfig,
	"users.removevip": groupsettings.PermConfig,
	// users.settitle/users.cleartitle (this task, Phase 4): {Perm:
	// groupsettings.PermConfig} — cross-checked against shared/commands/
	// commands.go's OLD registry entries ({ID: SetTitle, Perm: PermConfig},
	// {ID: ClearTitle, Perm: PermConfig}).
	"users.settitle":   groupsettings.PermConfig,
	"users.cleartitle": groupsettings.PermConfig,
	// federation.newfed/renamefed/joinfed/leavefed/fedinfo (this task,
	// Phase 4): all {Perm: groupsettings.PermConfig} — cross-checked
	// against shared/commands/commands.go's OLD registry entries (all
	// five: {..., Perm: groupsettings.PermConfig, Target: TargetNone}).
	"federation.newfed":    groupsettings.PermConfig,
	"federation.renamefed": groupsettings.PermConfig,
	"federation.joinfed":   groupsettings.PermConfig,
	"federation.leavefed":  groupsettings.PermConfig,
	"federation.fedinfo":   groupsettings.PermConfig,
	// scheduling.schedulepost (this task, Phase 4): {Perm:
	// groupsettings.PermConfig} — cross-checked against shared/commands/
	// commands.go's OLD registry entry ({ID: SchedulePost, Perm:
	// groupsettings.PermConfig, Target: TargetMessage}). listposts/
	// pausepost/resumepost/cancelpost are deliberately NOT registered here
	// — they stay on the old dispatch (see
	// registry.Definition.Execution.ScheduledPostAction's own doc comment
	// for the full triage) and so need no permission symbol until a real
	// YAML file for one of them exists.
	"scheduling.schedulepost": groupsettings.PermConfig,
	// notes.savenote/notes.clearnote and filters.savefilter/
	// filters.stopfilter (this task, Phase 4): all {Perm:
	// groupsettings.PermConfig} — cross-checked against shared/commands/
	// commands.go's OLD registry entries ({ID: SaveNote, Perm: PermConfig},
	// {ID: ClearNote, Perm: PermConfig}, {ID: SaveFilter, Perm: PermConfig},
	// {ID: StopFilter, Perm: PermConfig}), NOT permNone — unlike GetNote/
	// ListNotes/ListFilters (read-only, permNone, deliberately left
	// unmigrated), mutating the list requires the same config-tier
	// capability exempt/addvip/settitle already use.
	"notes.savenote":     groupsettings.PermConfig,
	"notes.clearnote":    groupsettings.PermConfig,
	"filters.savefilter": groupsettings.PermConfig,
	"filters.stopfilter": groupsettings.PermConfig,
	// federation.fban/federation.unfban (this task): {Perm:
	// groupsettings.PermConfig} — cross-checked against shared/commands/
	// commands.go's OLD registry entries ({ID: FBan, Perm: PermConfig},
	// {ID: UnFBan, Perm: PermConfig}), same tier as every other federation
	// command above, NOT groupsettings.PermBan — the OLD registry never
	// gave fban/unfban a moderation-tier bit despite their ban-like effect,
	// preserved exactly as-is (byte-identical permission behavior is this
	// migration's own hard requirement).
	"federation.fban":   groupsettings.PermConfig,
	"federation.unfban": groupsettings.PermConfig,
	// moderation.allowmention/unallowmention/allowlink/unallowlink (this
	// task, allow-lists): all {Perm: groupsettings.PermManageLocks} —
	// cross-checked against shared/commands/commands.go's OLD registry
	// entries (all four: {..., Perm: groupsettings.PermManageLocks, Target:
	// TargetNone}). Named "moderation.*" (not "users.*") since they mutate
	// the exception list for the link/mention structural locks — the same
	// category moderation.lock/moderation.unlock already live in, and a
	// different tier from PermConfig (exempt/vip/settitle/notes/filters):
	// PermManageLocks is specifically the "can toggle locks" capability
	// (groupsettings/types.go), not the broader "can change group config"
	// one.
	"moderation.allowmention":   groupsettings.PermManageLocks,
	"moderation.unallowmention": groupsettings.PermManageLocks,
	"moderation.allowlink":      groupsettings.PermManageLocks,
	"moderation.unallowlink":    groupsettings.PermManageLocks,
	// federation.addfedadmin/federation.removefedadmin (this task, the
	// last federation sub-family): {Perm: groupsettings.PermConfig} —
	// cross-checked against shared/commands/commands.go's OLD registry
	// entries ({ID: AddFedAdmin, Perm: PermConfig}, {ID: RemoveFedAdmin,
	// Perm: PermConfig}), same tier as fban/unfban and every other
	// federation command above.
	"federation.addfedadmin":    groupsettings.PermConfig,
	"federation.removefedadmin": groupsettings.PermConfig,
}

// actionSymbols maps a YAML definition's execution.action to the real
// models.ActionType action-worker already knows how to execute — never a
// new ActionType invented here.
//
// UNMUTE_USER -> models.ActionUnlock is not a typo: the old generic tail's
// own mapCommandToAction (services/command-handler/cmdhandler/
// permissions.go) has always produced models.ActionUnlock for the "unmute"
// command id — models.ActionUnlock's own doc comment in shared/models.go
// says so explicitly ("unlock_group" // unmute one user — see action-
// worker's execute()). There is no separate ActionUnmute constant; using
// one here would silently stop /unmute from working the moment it went
// through this engine.
// LOCK_GROUP/REOPEN_GROUP (this task) are consulted two different ways:
// def.Action() (used by every plain-ActionType command) resolves them the
// same as any other symbol, AND executor.ExecuteLock's own "whole group"
// branch ("قفل گروه"/"unlock group") delegates straight to Execute with
// the SAME Definition specifically because that branch genuinely IS a
// plain ActionType command (target none, no protected targets) — see
// executor/lock.go's own doc comment.
// WARN_USER (this task) maps onto the real models.ActionWarn — consulted
// only for executor.Result.Action reporting by executor.ExecuteWarn, never
// for a models.ActionRequest publish (the real escalation action, if any,
// is chosen at runtime by groupsettings.Settings.EffectiveWarnLimitAction
// inside the unmodified cmdhandler.handleWarn, not by this symbol).
//
// EXEMPT_USER/UNEXEMPT_USER/ADD_VIP/REMOVE_VIP (this task) are
// DELIBERATELY ABSENT from this table: exempt/unexempt/addvip/removevip
// are pure groupsettings.Settings list mutations with no models.ActionType
// equivalent at all (nothing is ever published to action-worker for them)
// — see command.schema.json's own doc comment on execution.action for why
// their execution.action value stays documentation-only, and
// executor.ExecuteListMembership's own doc comment for why it never calls
// Definition.Action().
//
// SET_USER_TITLE/CLEAR_USER_TITLE and CREATE_FEDERATION/RENAME_FEDERATION/
// JOIN_FEDERATION/LEAVE_FEDERATION/FEDERATION_INFO (Phase 4, this task) are
// likewise DELIBERATELY ABSENT: settitle/cleartitle mutate a per-user
// title field, and newfed/renamefed/joinfed/leavefed/fedinfo mutate the
// pgstore federation tables directly -- neither publishes a
// models.ActionRequest for its own mutation, so
// executor.ExecuteCustomTitle/ExecuteFederation never call
// Definition.Action() either, same reasoning as ExecuteListMembership
// above.
var actionSymbols = map[string]models.ActionType{
	"BAN_USER":     models.ActionBan,
	"KICK_USER":    models.ActionKick,
	"MUTE_USER":    models.ActionMute,
	"PROMOTE_USER": models.ActionPromote,
	"DEMOTE_USER":  models.ActionDemote,
	"UNBAN_USER":   models.ActionUnban,
	"UNMUTE_USER":  models.ActionUnlock,
	"LOCK_GROUP":   models.ActionLockGroup,
	"REOPEN_GROUP": models.ActionReopenGroup,
	"WARN_USER":    models.ActionWarn,
}

// resolvePermission looks up the first (Phase 0: only) required
// permission symbol.
func resolvePermission(symbols []string) (int, error) {
	if len(symbols) == 0 {
		return 0, fmt.Errorf("permission.required is empty")
	}
	perm, ok := permissionSymbols[symbols[0]]
	if !ok {
		return 0, fmt.Errorf("unknown permission symbol %q", symbols[0])
	}
	return perm, nil
}

// resolveAction looks up execution.action.
func resolveAction(symbol string) (models.ActionType, error) {
	action, ok := actionSymbols[symbol]
	if !ok {
		return "", fmt.Errorf("unknown execution.action symbol %q", symbol)
	}
	return action, nil
}

// targetShape maps target.types to the existing commands.TargetShape. Any
// combination of "user"/"reply"/"id" is the same TargetUser shape
// (resolveTarget already resolves all three as one path); "none" is
// TargetNone; "message" is TargetMessage (added this task, Phase 4, for
// scheduling.schedulepost — the first migrated command whose OLD
// shared/commands/commands.go registry entry set Target: TargetMessage);
// an empty/unrecognized list defaults to TargetUser, matching
// shared/commands.Spec's own zero-value convention.
func targetShape(types []string) commands.TargetShape {
	for _, t := range types {
		if t == "none" {
			return commands.TargetNone
		}
		if t == "message" {
			return commands.TargetMessage
		}
	}
	return commands.TargetUser
}

// ToLegacySpec builds a shared/commands.Spec for this definition,
// overriding only Route/Perm/Target — Triggers and everything else
// (ID kept as the OLD legacy ID string, not this file's namespaced
// "moderation.ban") are carried over from legacy/legacyOK verbatim, so
// every caller of shared/commands.Get that doesn't care about the new
// engine (dispatcher's Route check, publiccommands_test.go's Triggers
// assertions, ...) keeps seeing the exact same shape it always has.
//
// Route is always RouteCommand for Phase 0 (no YAML-defined command has
// used RouteUtility yet, and this pilot doesn't need it).
func (d *Definition) ToLegacySpec(legacy commands.Spec, legacyOK bool) (commands.Spec, error) {
	perm, err := resolvePermission(d.Permission.Required)
	if err != nil {
		return commands.Spec{}, err
	}
	spec := legacy
	if !legacyOK {
		spec = commands.Spec{ID: commands.ID(d.LegacyID)}
	}
	spec.Route = commands.RouteCommand
	spec.Perm = perm
	spec.Target = targetShape(d.Target.Types)
	return spec, nil
}

// Action resolves this definition's execution.action symbol.
func (d *Definition) Action() (models.ActionType, error) {
	return resolveAction(d.Execution.Action)
}

// TargetsGroup reports whether this command acts on the whole group
// rather than a resolved user (target.types contains "none") — mirrors
// commands.TargetNone's meaning exactly.
func (d *Definition) TargetsGroup() bool {
	for _, t := range d.Target.Types {
		if t == "none" {
			return true
		}
	}
	return false
}

// settingsToggleKind is the one recognized value of execution.kind that
// routes a command through executor.ExecuteLock instead of Execute — see
// Definition.Execution.Kind's own doc comment (types.go).
const settingsToggleKind = "settings_toggle"

// IsSettingsToggle reports whether this definition uses the bespoke
// lock/unlock shape (executor.ExecuteLock) rather than the plain
// ActionType shape (executor.Execute) — the one branch point
// cmdhandler's handleEngineCommand needs to make.
func (d *Definition) IsSettingsToggle() bool {
	return d.Execution.Kind == settingsToggleKind
}

// LockDirectionLocked reports whether resolving a named lock under this
// definition should turn it ON (true, "lock" direction, e.g. lock.yaml)
// or OFF (false, "unlock" direction, unlock.yaml) — the `locked` argument
// handleLockNameCommand/handleLockModeCommand/
// handleLockNameCommandForTopic all take, mirroring handler.go's own
// `action == models.ActionLockGroup` check exactly.
func (d *Definition) LockDirectionLocked() bool {
	return d.Execution.SettingsToggle.Direction == "lock"
}

// SupportsLockMode reports whether this definition parses a trailing
// mode word (اخطار/سکوت/مسدود/...) — see Execution.SettingsToggle's own
// doc comment.
func (d *Definition) SupportsLockMode() bool {
	return d.Execution.SettingsToggle.SupportsMode
}

// warnEscalationKind is the one recognized value of execution.kind that
// routes a command through executor.ExecuteWarn instead of Execute — see
// Definition.Execution.Kind's own doc comment (types.go). Only warn.yaml
// uses this today.
const warnEscalationKind = "warn_escalation"

// IsWarnEscalation reports whether this definition uses warn's bespoke
// shape (executor.ExecuteWarn: resolve target, apply protected-target
// policy, then delegate the warn-count/escalation/confirmation/audit
// side effects entirely to the real, unmodified cmdhandler.handleWarn) —
// the branch point cmdhandler's handleEngineCommand needs to make,
// alongside IsSettingsToggle/IsListMembership.
func (d *Definition) IsWarnEscalation() bool {
	return d.Execution.Kind == warnEscalationKind
}

// listMembershipKind is the one recognized value of execution.kind that
// routes a command through executor.ExecuteListMembership instead of
// Execute — see Definition.Execution.Kind's own doc comment (types.go).
// exempt.yaml/unexempt.yaml/addvip.yaml/removevip.yaml all use this.
const listMembershipKind = "list_membership"

// IsListMembership reports whether this definition uses the exempt/vip
// shape (executor.ExecuteListMembership: add/remove a resolved user
// target from a named groupsettings.Settings list, delegating entirely to
// the real, unmodified cmdhandler.handleExemptCommand/handleVIPCommand) —
// the branch point cmdhandler's handleEngineCommand needs to make,
// alongside IsSettingsToggle/IsWarnEscalation.
func (d *Definition) IsListMembership() bool {
	return d.Execution.Kind == listMembershipKind
}

// ListMembershipList reports which named settings list this definition
// mutates ("exemptions" or "vip") — see Execution.ListMembership's own
// doc comment.
func (d *Definition) ListMembershipList() string {
	return d.Execution.ListMembership.List
}

// ListMembershipDirectionAdd reports whether resolving a target under
// this definition should ADD it to the list (true, e.g. exempt.yaml/
// addvip.yaml) or REMOVE it (false, unexempt.yaml/removevip.yaml).
func (d *Definition) ListMembershipDirectionAdd() bool {
	return d.Execution.ListMembership.Direction == "add"
}

// customTitleKind is the one recognized value of execution.kind that
// routes a command through executor.ExecuteCustomTitle instead of Execute
// — see Definition.Execution.Kind's own doc comment (types.go). settitle
// and cleartitle both use this (Phase 4, this task).
const customTitleKind = "custom_title"

// IsCustomTitle reports whether this definition uses the settitle/
// cleartitle shape (executor.ExecuteCustomTitle: delegate entirely to the
// real, unmodified cmdhandler.handleSetTitleCommand/handleClearTitleCommand)
// — the branch point cmdhandler's handleEngineCommand needs to make,
// alongside IsSettingsToggle/IsWarnEscalation/IsListMembership/
// IsFederationAction.
func (d *Definition) IsCustomTitle() bool {
	return d.Execution.Kind == customTitleKind
}

// CustomTitleDirectionSet reports whether this definition should set a
// title (true, settitle.yaml) or clear one (false, cleartitle.yaml).
func (d *Definition) CustomTitleDirectionSet() bool {
	return d.Execution.CustomTitle.Direction == "set"
}

// federationActionKind is the one recognized value of execution.kind that
// routes a command through executor.ExecuteFederation instead of Execute
// — see Definition.Execution.Kind's own doc comment (types.go).
// newfed/renamefed/joinfed/leavefed/fedinfo all use this (Phase 4, this
// task).
const federationActionKind = "federation_action"

// IsFederationAction reports whether this definition uses the
// newfed/renamefed/joinfed/leavefed/fedinfo shape
// (executor.ExecuteFederation: no user target, delegate entirely to one
// real, unmodified cmdhandler function selected by FederationOperation) —
// the branch point cmdhandler's handleEngineCommand needs to make,
// alongside IsSettingsToggle/IsWarnEscalation/IsListMembership/
// IsCustomTitle.
func (d *Definition) IsFederationAction() bool {
	return d.Execution.Kind == federationActionKind
}

// FederationOperation reports which real cmdhandler function this
// definition delegates to: "create", "rename", "join", "leave", or
// "info" — see Execution.FederationAction's own doc comment.
func (d *Definition) FederationOperation() string {
	return d.Execution.FederationAction.Operation
}

// scheduledPostActionKind is the one recognized value of execution.kind
// that routes a command through executor.ExecuteScheduledPost instead of
// Execute — see Definition.Execution.Kind's own doc comment (types.go).
// Only schedulepost.yaml uses this today (Phase 4, this task).
const scheduledPostActionKind = "scheduled_post_action"

// IsScheduledPostAction reports whether this definition uses
// schedulepost's shape (executor.ExecuteScheduledPost: no user target,
// delegate entirely to the real, unmodified
// cmdhandler.handleSchedulePostCommand) — the branch point cmdhandler's
// handleEngineCommand needs to make, alongside IsSettingsToggle/
// IsWarnEscalation/IsListMembership/IsCustomTitle/IsFederationAction.
func (d *Definition) IsScheduledPostAction() bool {
	return d.Execution.Kind == scheduledPostActionKind
}

// ScheduledPostOperation reports which real cmdhandler function this
// definition delegates to — only "create" is implemented today, see
// Execution.ScheduledPostAction's own doc comment.
func (d *Definition) ScheduledPostOperation() string {
	return d.Execution.ScheduledPostAction.Operation
}

// namedEntryKind is the one recognized value of execution.kind that
// routes a command through executor.ExecuteNamedEntry instead of Execute
// — see Definition.Execution.Kind's own doc comment (types.go).
// savenote/clearnote/savefilter/stopfilter all use this (Phase 4, this
// task).
const namedEntryKind = "named_entry"

// IsNamedEntry reports whether this definition uses the notes/filters
// shape (executor.ExecuteNamedEntry: a group-scoped, string-keyed
// named-entry mutation, delegating entirely to one of four real,
// unmodified cmdhandler functions) — the branch point cmdhandler's
// handleEngineCommand needs to make, alongside IsSettingsToggle/
// IsWarnEscalation/IsListMembership/IsCustomTitle/IsFederationAction/
// IsScheduledPostAction.
func (d *Definition) IsNamedEntry() bool {
	return d.Execution.Kind == namedEntryKind
}

// NamedEntryType reports which named-entry family this definition
// mutates — "note", "filter", "mention", or "domain" — see
// Execution.NamedEntry's own doc comment.
func (d *Definition) NamedEntryType() string {
	return d.Execution.NamedEntry.Entry
}

// NamedEntryDirectionAdd reports whether resolving this definition should
// ADD an entry (true, savenote.yaml/savefilter.yaml) or REMOVE one
// (false, clearnote.yaml/stopfilter.yaml).
func (d *Definition) NamedEntryDirectionAdd() bool {
	return d.Execution.NamedEntry.Direction == "add"
}

// federationBanActionKind is the one recognized value of execution.kind
// that routes a command through executor.ExecuteFederationBan instead of
// Execute — see Definition.Execution.Kind's own doc comment (types.go).
// fban.yaml/unfban.yaml both use this (this task).
const federationBanActionKind = "federation_ban_action"

// IsFederationBanAction reports whether this definition uses the
// fban/unfban shape (executor.ExecuteFederationBan: a resolved real user
// target, delegating entirely to one real, unmodified cmdhandler function
// selected by FederationBanOperation, which does its own federation-admin
// gating and per-group fan-out) — the branch point cmdhandler's
// handleEngineCommand needs to make, alongside IsSettingsToggle/
// IsWarnEscalation/IsListMembership/IsCustomTitle/IsFederationAction/
// IsScheduledPostAction/IsNamedEntry.
func (d *Definition) IsFederationBanAction() bool {
	return d.Execution.Kind == federationBanActionKind
}

// FederationBanOperation reports which real cmdhandler function this
// definition delegates to: "ban" (fban.yaml) or "unban" (unfban.yaml) —
// see Execution.FederationBanAction's own doc comment.
func (d *Definition) FederationBanOperation() string {
	return d.Execution.FederationBanAction.Operation
}
