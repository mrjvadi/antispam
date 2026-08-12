package botregistry

import "time"

// Capability is a bot's Telegram admin right inside one group — distinct
// from shared/groupsettings' Perm* bitmask, which represents a *group
// admin's* app-level permission. A bot capability answers "can this bot
// call banChatMember here", not "may this user run /ban".
type Capability int

const (
	// CapNone means "no specific Telegram admin right required" — used for
	// actions like sending a warn message or unpinning, where Telegram
	// doesn't require ban/mute/delete/restrict rights and this registry
	// doesn't yet track finer-grained rights (e.g. can_pin_messages). Any
	// bot recorded as a group member satisfies it.
	CapNone Capability = iota - 1
	CapBan
	CapMute
	CapDelete
	CapRestrict
)

// Candidate is one bot's eligibility record for a group, merging the
// Postgres-backed membership/capability facts with live Redis health.
type Candidate struct {
	BotID       int64 `json:"bot_id"`
	CanBan      bool  `json:"can_ban"`
	CanMute     bool  `json:"can_mute"`
	CanDelete   bool  `json:"can_delete"`
	CanRestrict bool  `json:"can_restrict"`
}

// Has reports whether this candidate holds the given capability.
func (c Candidate) Has(cap Capability) bool {
	switch cap {
	case CapNone:
		return true
	case CapBan:
		return c.CanBan
	case CapMute:
		return c.CanMute
	case CapDelete:
		return c.CanDelete
	case CapRestrict:
		return c.CanRestrict
	default:
		return false
	}
}

// ── Bot visibility facts (plan 011 §4.3, plan 051) ────────────────────────────
// ObservationCoverage is the Bot Registry's versioned record of what a given
// bot can actually observe in a given group. Plan 011 §4.3 is explicit that
// visibility_mode "نباید از حدس ساخته شود" (must not be built from a guess):
// it must come from getMe's can_read_all_group_messages plus the latest
// my_chat_member/permission snapshot, and must fall back to "unknown" (with
// auto mode disabled) whenever that snapshot isn't fresh. The field shape
// below matches the master plan's own §4.3 Go type verbatim, json/bson tags
// included, so the eventual group-intelligence service (Phase C, not built
// yet) can persist this to Mongo without a struct migration.
//
// This sub-step (plan 051) populates StartedAt, LastObservedAt,
// VisibilityMode, BotIsAdmin, PrivacyDisabled, HistoricalCoverage, and
// DeletionCoverage. BotToBotEnabled, ReactionsEnabled, MessagesObserved,
// UniqueContributors, WindowStart, and WindowEnd are deliberately left at
// their Go zero value here — no fact source for them exists yet (they need
// the aggregation/consumer pipeline Plan 011 Phase C items 1 and 4 build,
// explicitly not attempted in this sub-step). This mirrors plan 049's own
// practice of documenting an excluded field's specific reason rather than
// silently leaving it out of the type.
type ObservationCoverage struct {
	StartedAt          time.Time `json:"started_at" bson:"started_at"`
	LastObservedAt     time.Time `json:"last_observed_at" bson:"last_observed_at"`
	VisibilityMode     string    `json:"visibility_mode" bson:"visibility_mode"`
	HistoricalCoverage string    `json:"historical_coverage" bson:"historical_coverage"`
	DeletionCoverage   string    `json:"deletion_coverage" bson:"deletion_coverage"`
	BotIsAdmin         bool      `json:"bot_is_admin" bson:"bot_is_admin"`
	PrivacyDisabled    bool      `json:"privacy_disabled" bson:"privacy_disabled"`
	BotToBotEnabled    bool      `json:"bot_to_bot_enabled" bson:"bot_to_bot_enabled"`
	ReactionsEnabled   bool      `json:"reactions_enabled" bson:"reactions_enabled"`
	MessagesObserved   int64     `json:"messages_observed" bson:"messages_observed"`
	UniqueContributors int       `json:"unique_contributors" bson:"unique_contributors"`
	WindowStart        time.Time `json:"window_start" bson:"window_start"`
	WindowEnd          time.Time `json:"window_end" bson:"window_end"`
}

// VisibilityMode values — plan 011 §4.3's enum verbatim. Never set directly
// anywhere in this codebase; always the output of DeriveVisibilityMode so a
// caller can't accidentally guess one.
const (
	VisibilityModeAdminFull       = "admin_full"
	VisibilityModePrivacyDisabled = "privacy_disabled"
	VisibilityModePrivacyLimited  = "privacy_limited"
	VisibilityModeUnknown         = "unknown"
)

// HistoricalCoverageSinceFeatureEnabledOnly is plan 011 §4.3's only
// currently-defined HistoricalCoverage value — this project never had a
// message-observation feature enabled before this fact even had a place to
// live, so no other value is possible yet.
const HistoricalCoverageSinceFeatureEnabledOnly = "since_feature_enabled_only"

// DeletionCoverage values — plan 011 §4.3's enum verbatim. This sub-step has
// no deletion-tracking pipeline yet (a distinct, larger future piece), so
// every record this sub-step writes uses DeletionCoverageUnavailable; the
// other two values are defined now so a future consumer's enum doesn't need
// a migration once that pipeline exists.
const (
	DeletionCoverageConfirmedBotActionsOnly = "confirmed_bot_actions_only"
	DeletionCoverageBusinessUpdatesOnly     = "business_updates_only"
	DeletionCoverageUnavailable             = "unavailable"
)

// DeriveVisibilityMode computes VisibilityMode from the two facts plan 011
// §4.3 requires it be built from — never guessed. botIsAdmin and
// canReadAllGroupMessages are the latest known values; fresh must reflect
// whether those values were captured recently enough to trust right now
// (computed by the caller against however old LastObservedAt is) — a stale
// snapshot always resolves to VisibilityModeUnknown regardless of what it
// last recorded, per the master plan's own "اگر fact تازه نیست، unknown و
// auto mode غیرفعال است" rule.
func DeriveVisibilityMode(botIsAdmin, canReadAllGroupMessages, fresh bool) string {
	if !fresh {
		return VisibilityModeUnknown
	}
	if botIsAdmin {
		// A group-admin bot receives every message regardless of the Group
		// Privacy setting — verified against GramIO's and aiogram's getMe/
		// User docs during plan 051 (see plan 051's own citations): admin
		// status alone determines full visibility, independent of
		// can_read_all_group_messages.
		return VisibilityModeAdminFull
	}
	if canReadAllGroupMessages {
		return VisibilityModePrivacyDisabled
	}
	return VisibilityModePrivacyLimited
}
