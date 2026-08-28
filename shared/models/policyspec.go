// policyspec.go implements plan 019 §Target Architecture's PolicySpec —
// the single per-feature punishment model meant to eventually replace
// BuildActionsFromViolations's fixed severity-1/2/3 ladder, one feature at
// a time. This is plan 026 (Plan 019 Migration Plan Phase A): the core
// model plus a policy-lookup path with an unconditional fallback to
// today's exact severity behavior — no existing Rule Engine rule sets a
// PolicyKey yet, so nothing about current behavior changes.
package models

// PolicyAction is plan 019's exact action enum for a per-feature policy.
type PolicyAction string

const (
	PolicyActionOff        PolicyAction = "off"
	PolicyActionNotify     PolicyAction = "notify"
	PolicyActionWarn       PolicyAction = "warn"
	PolicyActionDeleteOnly PolicyAction = "delete_only"
	PolicyActionMute       PolicyAction = "mute"
	PolicyActionKick       PolicyAction = "kick"
	PolicyActionBan        PolicyAction = "ban"
)

// ToActionType maps a PolicyAction onto the existing ActionType constants
// action-worker already knows how to execute — no new action primitive is
// needed for PolicySpec. Off and Notify report ok=false: Off is no
// moderation action at all, and Notify is an ephemeral notice (plan 018
// Phase D's capability), not a punitive action with an ActionType of its
// own. DeleteOnly deliberately still maps to (ActionDelete, true) — a
// PolicySpec carrying Action=DeleteOnly with Delete left unset (as a caller
// might construct standalone, e.g. policyOrDeleteActions's own unit tests)
// must still delete the message on its own; see actionsFromPolicy for how
// this is reconciled with PolicySpec.Delete without double-publishing an
// identical ActionDelete when both are set (lockmode.go's real production
// shape always sets Delete=true alongside Action, for every mode — found
// 2026-08-28 while investigating a forward-lock report that turned out to
// be an unrelated VIP-exemption test artifact, but this duplicate publish
// was real and present on every hit of any lock in "delete" mode).
func (a PolicyAction) ToActionType() (ActionType, bool) {
	switch a {
	case PolicyActionDeleteOnly:
		return ActionDelete, true
	case PolicyActionMute:
		return ActionMute, true
	case PolicyActionKick:
		return ActionKick, true
	case PolicyActionBan:
		return ActionBan, true
	case PolicyActionWarn:
		return ActionWarn, true
	default: // PolicyActionOff, PolicyActionNotify, or anything unrecognized
		return "", false
	}
}

// PolicyKey identifies which feature a PolicySpec governs — e.g.
// "media.photo", "content.script.cyrillic". A Violation with an empty
// PolicyKey (every violation any rule produces today) always uses the
// severity fallback; see BuildActionsFromViolations.
type PolicyKey string

// PolicyScope is the minimal placeholder shape for per-feature exceptions
// — full scoped-exception semantics (matching a user/channel/domain
// against the triggering message) are Plan 019 Phase B+'s job. This pass
// only defines the field so PolicySpec is structurally complete, not an
// empty shell; nothing reads PolicyScope's contents yet.
//
// Carries both json and bson tags: this type is persisted directly in
// groupsettings.Settings.Policies (JSON, the Redis-cached shape) and in
// mongostore.GroupSettingsDoc.Policies (bson, the Mongo source of truth)
// — shared/models has no import-cycle risk with either package (unlike
// groupsettings.RulePolicy, which needed a separate mongostore-side
// RulePolicyDoc mirror precisely because mongostore can't import
// groupsettings), so one type serves both instead of a parallel mirror.
type PolicyScope struct {
	Users    []int64  `json:"users,omitempty" bson:"users,omitempty"`
	Channels []int64  `json:"channels,omitempty" bson:"channels,omitempty"`
	Domains  []string `json:"domains,omitempty" bson:"domains,omitempty"`
}

// PolicySpec is one feature's configured punishment — plan 019's own Go
// sketch, field-for-field. See PolicyScope's doc comment for why this
// carries both json and bson tags directly rather than a mirrored Doc type.
type PolicySpec struct {
	Enabled bool         `json:"enabled" bson:"enabled"`
	Action  PolicyAction `json:"action" bson:"action"`
	// Duration is seconds; 0 = permanent. Validate with ValidateDuration
	// (plan 018 Phase A's clamp) before this reaches an ActionRequest —
	// PolicySpec itself doesn't validate on construction, matching how
	// ActionRequest.Duration is validated at the point it's consumed, not
	// at every point it's set.
	Duration int64 `json:"duration_seconds,omitempty" bson:"duration_seconds,omitempty"`
	// Delete is independent of Action — a mute policy can also delete the
	// triggering message, matching the existing severity-2 path's
	// dual-action (delete+mute) shape.
	Delete     bool        `json:"delete,omitempty" bson:"delete,omitempty"`
	Notify     bool        `json:"notify,omitempty" bson:"notify,omitempty"`
	Exceptions PolicyScope `json:"exceptions,omitempty" bson:"exceptions,omitempty"`
}
