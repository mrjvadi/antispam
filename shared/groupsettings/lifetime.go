// lifetime.go implements plan 015 §5's typed message-lifetime policy model
// (Plan 015 Phase B, item 1: "type/validator section 5 را در contract
// Plan 013 اضافه کن"). This is a policy/configuration-level type — how an
// admin (or a system default) says a message SHOULD be handled — distinct
// from shared/telegramui.MessageLifetime, which is the already-shipped
// (Plan 013 §6.4) RESOLVED, render-time value a producer actually sends to
// Telegram (just "permanent" or "N seconds," no mode, no precedence).
//
// A real naming collision was caught here rather than walked into blindly:
// plan 015 §5 says "if Plan 013 built synonymous types, reuse the names,"
// but Plan 013's shared/telegramui.MessageLifetime is NOT actually
// synonymous with what §5 specifies — it has no Mode, no session/inherit
// semantics, no precedence chain, because it's deliberately the simplified
// OUTPUT of resolving all of that. Reusing the name here would have meant
// two different types called MessageLifetime doing two different jobs in
// two packages, or silently overloading the shipped one and breaking Plan
// 013's own contract. Instead this file defines the richer POLICY type
// under its own name (MessageLifetimePolicy) and provides Resolve/ToOutput
// as the explicit bridge from policy to Plan 013's existing presentation
// type — the two types now have a documented relationship instead of an
// accidental naming clash.
package groupsettings

import (
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/telegramui"
)

// MessageLifetimeMode is plan 015 §5's four lifetime modes.
type MessageLifetimeMode string

const (
	// LifetimeInheritGroup defers to the surface's group policy, then the
	// group default, then the system default (§5.2's precedence chain) —
	// this is the meaning of a nil/unset policy, and also an explicit,
	// storable choice (e.g. to override a MessageTemplate's own
	// DeleteAfterSecs back to "just inherit like everything else").
	LifetimeInheritGroup MessageLifetimeMode = "inherit_group"
	// LifetimeKeep means: never schedule a cleanup job for this message.
	LifetimeKeep MessageLifetimeMode = "keep"
	// LifetimeDeleteAfter requires a positive DeleteAfterSeconds.
	LifetimeDeleteAfter MessageLifetimeMode = "delete_after"
	// LifetimeSession ties the message's life to a panel/flow's own
	// close/timeout event, with MaxDeferralSeconds as a safety-expiry
	// upper bound in case that close/timeout event never fires (a crashed
	// worker, an admin who never finishes a flow) — see §5.1.
	LifetimeSession MessageLifetimeMode = "session"
)

// IsValid reports whether m is one of the four modes this package knows
// about. An unrecognized mode (a future version's mode this build predates,
// or corrupt storage) must fail closed to LifetimeKeep and be counted as a
// metric, per §5.1's explicit "unknown mode fail closed به keep و metric،
// نه حذف تصادفی" — never silently deleted, never treated as a valid mode.
func (m MessageLifetimeMode) IsValid() bool {
	switch m {
	case LifetimeInheritGroup, LifetimeKeep, LifetimeDeleteAfter, LifetimeSession:
		return true
	default:
		return false
	}
}

// MessageSurface is plan 015 §5's message-category enum — which KIND of
// bot-authored message this is, independent of which group it's in. Used
// to key per-surface group policy (§5.2's "per-surface group policy"
// precedence level) so e.g. moderation notices and welcome messages can
// have different default lifetimes in the same group.
type MessageSurface string

const (
	SurfaceModerationNotice MessageSurface = "moderation_notice"
	SurfaceCommandReceipt   MessageSurface = "command_receipt"
	SurfacePanel            MessageSurface = "panel"
	SurfaceWelcome          MessageSurface = "welcome"
	SurfaceGoodbye          MessageSurface = "goodbye"
	SurfaceRules            MessageSurface = "rules"
	SurfaceUtility          MessageSurface = "utility"
	SurfaceReport           MessageSurface = "report"
	SurfaceAdvertisement    MessageSurface = "advertisement"
	SurfaceLogAudit         MessageSurface = "log_audit"
)

// MessageLifetimePolicy is plan 015 §5's MessageLifetime type, named
// MessageLifetimePolicy in this codebase to avoid colliding with the
// already-shipped, differently-scoped shared/telegramui.MessageLifetime —
// see this file's package doc comment above.
type MessageLifetimePolicy struct {
	Mode MessageLifetimeMode `json:"mode"`
	// DeleteAfterSeconds is required and must be positive when Mode is
	// LifetimeDeleteAfter; meaningless (and ignored) for every other mode.
	DeleteAfterSeconds *int `json:"delete_after_seconds,omitempty"`
	// MaxDeferralSeconds bounds LifetimeSession's safety-expiry — see
	// LifetimeSession's doc comment. Meaningless for every other mode.
	MaxDeferralSeconds *int `json:"max_deferral_seconds,omitempty"`
}

// PlatformLifetimeBounds carries the deployment-configurable min/max a
// LifetimeDeleteAfter (and LifetimeSession's MaxDeferralSeconds) value must
// fall within — §5.1: "حداقل platform مثلاً 10 ثانیه و حداکثر زیر Telegram
// deadline، configurable باشد؛ group cannot override platform min/max."
// This is deliberately a caller-supplied parameter to Validate, not a
// package-level constant, so an operator can tune it without a code
// change — but no group-level policy can ever widen it, which is why
// Validate takes it as an argument rather than reading it from the policy
// being validated.
type PlatformLifetimeBounds struct {
	MinSeconds int
	MaxSeconds int
}

// DefaultPlatformLifetimeBounds is a reasonable starting point (§5.1's own
// example minimum of 10s; an upper bound comfortably below any Telegram
// API deadline this project has observed) — operators are expected to
// tune this per §5.1's "configurable" requirement, not treat it as fixed.
var DefaultPlatformLifetimeBounds = PlatformLifetimeBounds{MinSeconds: 10, MaxSeconds: 172800} // 48h

// Validate enforces §5.1's validation rules for a policy that is NOT
// LifetimeInheritGroup (inherit_group has nothing of its own to validate —
// it's pure deferral). A caller must resolve inherit_group away (see
// ResolveMessageLifetime) before calling Validate on the result, or skip
// validation entirely for a still-inherit_group value.
func (p MessageLifetimePolicy) Validate(bounds PlatformLifetimeBounds) error {
	if !p.Mode.IsValid() {
		return fmt.Errorf("unknown lifetime mode %q", p.Mode)
	}
	switch p.Mode {
	case LifetimeDeleteAfter:
		if p.DeleteAfterSeconds == nil || *p.DeleteAfterSeconds <= 0 {
			return fmt.Errorf("delete_after requires a positive delete_after_seconds")
		}
		if *p.DeleteAfterSeconds < bounds.MinSeconds {
			return fmt.Errorf("delete_after_seconds %d is below the platform minimum %d", *p.DeleteAfterSeconds, bounds.MinSeconds)
		}
		if *p.DeleteAfterSeconds > bounds.MaxSeconds {
			return fmt.Errorf("delete_after_seconds %d exceeds the platform maximum %d", *p.DeleteAfterSeconds, bounds.MaxSeconds)
		}
	case LifetimeSession:
		if p.MaxDeferralSeconds != nil {
			if *p.MaxDeferralSeconds <= 0 {
				return fmt.Errorf("session max_deferral_seconds must be positive when set")
			}
			if *p.MaxDeferralSeconds > bounds.MaxSeconds {
				return fmt.Errorf("max_deferral_seconds %d exceeds the platform maximum %d", *p.MaxDeferralSeconds, bounds.MaxSeconds)
			}
		}
	case LifetimeKeep, LifetimeInheritGroup:
		// Nothing to validate — keep has no duration, inherit_group defers
		// entirely (see this func's own doc comment about when to call it).
	}
	return nil
}

// LifetimePrecedenceInputs bundles every precedence level §5.2 defines, in
// the exact order they're checked. Any level left nil (or explicitly
// LifetimeInheritGroup) is skipped in favor of the next.
//
//	trusted per-message explicit policy
//	  > MessageTemplate.DeleteAfterSecs
//	  > per-surface group policy
//	  > group default
//	  > system default
//	  > safe keep
type LifetimePrecedenceInputs struct {
	// TrustedExplicit is a per-message policy only a trusted internal
	// caller may set (§5.1: "producer حق ارسال raw internal reason به
	// text field را ندارد" — the same "producer isn't fully trusted"
	// posture extends here: this level exists for callers that ARE
	// trusted, e.g. a future scheduled-post feature with its own explicit
	// per-post lifetime, not for arbitrary producer input).
	TrustedExplicit *MessageLifetimePolicy
	// TemplateDeleteAfterSecs is a MessageTemplate's own legacy field
	// (groupsettings.MessageTemplate.DeleteAfterSecs) — kept as a raw
	// *int, not a MessageLifetimePolicy, since that's its actual shipped
	// shape; nil or <= 0 means "not set" and this level is skipped
	// (matching §5.2's own "0 در legacy AutoDeleteSecs یعنی keep" rule for
	// the sibling AutoDeleteSecs field — see LegacyAutoDeleteSecsToPolicy).
	TemplateDeleteAfterSecs *int
	// PerSurfaceGroupPolicy is the group's own policy for this specific
	// MessageSurface, if it has configured one.
	PerSurfaceGroupPolicy *MessageLifetimePolicy
	// GroupDefault is the group's blanket policy when no per-surface
	// override exists.
	GroupDefault *MessageLifetimePolicy
	// SystemDefault is the installation-wide fallback when the group has
	// configured nothing at all.
	SystemDefault *MessageLifetimePolicy
}

// ResolveMessageLifetime walks §5.2's precedence chain and returns the
// first level that is both present and not itself LifetimeInheritGroup
// (an explicit inherit_group at any level is "skip me," not "stop here"),
// falling back to LifetimeKeep — the "safe keep" bottom of the chain —
// when every level is absent or itself inherits. This function never
// returns an invalid policy silently: if the resolved level fails
// Validate, the error is returned and the caller must fail closed to
// LifetimeKeep itself (this function does not do that substitution for
// the caller, since only the caller can decide how to surface/log/count
// that fail-closed event — see MessageLifetimeMode.IsValid's own doc
// comment on why this matters).
func ResolveMessageLifetime(in LifetimePrecedenceInputs, bounds PlatformLifetimeBounds) (MessageLifetimePolicy, error) {
	candidates := make([]MessageLifetimePolicy, 0, 4)

	if in.TrustedExplicit != nil {
		candidates = append(candidates, *in.TrustedExplicit)
	}
	if in.TemplateDeleteAfterSecs != nil && *in.TemplateDeleteAfterSecs > 0 {
		secs := *in.TemplateDeleteAfterSecs
		candidates = append(candidates, MessageLifetimePolicy{Mode: LifetimeDeleteAfter, DeleteAfterSeconds: &secs})
	}
	if in.PerSurfaceGroupPolicy != nil {
		candidates = append(candidates, *in.PerSurfaceGroupPolicy)
	}
	if in.GroupDefault != nil {
		candidates = append(candidates, *in.GroupDefault)
	}
	if in.SystemDefault != nil {
		candidates = append(candidates, *in.SystemDefault)
	}

	for _, c := range candidates {
		if c.Mode == LifetimeInheritGroup {
			continue
		}
		if err := c.Validate(bounds); err != nil {
			return MessageLifetimePolicy{}, err
		}
		return c, nil
	}

	return MessageLifetimePolicy{Mode: LifetimeKeep}, nil
}

// LegacyAutoDeleteSecsToPolicy adapts the pre-Plan-015 legacy
// AutoDeleteSecs int (system config's AUTO_DELETE_SECS, or
// groupsettings.Settings.AutoDeleteSecs) into a MessageLifetimePolicy,
// preserving §5.2's explicit legacy semantics: "nil یعنی inherit. 0 در
// legacy AutoDeleteSecs یعنی keep." A positive value becomes
// LifetimeDeleteAfter. This is the one place that distinction is made
// explicit in code, since the two nil-like values (absent vs. zero) mean
// two different things here and it would be easy to collapse them by
// accident in an adapter written without this comment.
func LegacyAutoDeleteSecsToPolicy(autoDeleteSecs *int) MessageLifetimePolicy {
	if autoDeleteSecs == nil {
		return MessageLifetimePolicy{Mode: LifetimeInheritGroup}
	}
	if *autoDeleteSecs <= 0 {
		return MessageLifetimePolicy{Mode: LifetimeKeep}
	}
	secs := *autoDeleteSecs
	return MessageLifetimePolicy{Mode: LifetimeDeleteAfter, DeleteAfterSeconds: &secs}
}

// ToTelegramUILifetime bridges a resolved (non-inherit_group,
// non-session) MessageLifetimePolicy down to Plan 013's already-shipped
// render-time shared/telegramui.MessageLifetime — the explicit
// policy-to-presentation relationship this file's package doc comment
// promises. LifetimeSession has no meaningful direct translation (its
// real deletion trigger is a future close/timeout event, not a fixed
// duration) — callers with a session-mode policy must resolve that event
// themselves and are expected to call this only once they have a concrete
// "delete after N seconds" or "keep" decision; passing LifetimeSession
// here returns an error rather than guessing at a duration.
func ToTelegramUILifetime(p MessageLifetimePolicy) (telegramui.MessageLifetime, error) {
	switch p.Mode {
	case LifetimeKeep:
		return telegramui.MessageLifetime{Permanent: true}, nil
	case LifetimeDeleteAfter:
		if p.DeleteAfterSeconds == nil || *p.DeleteAfterSeconds <= 0 {
			return telegramui.MessageLifetime{}, fmt.Errorf("delete_after policy has no positive delete_after_seconds")
		}
		return telegramui.MessageLifetime{Permanent: false, AfterSeconds: int64(*p.DeleteAfterSeconds)}, nil
	case LifetimeSession:
		return telegramui.MessageLifetime{}, fmt.Errorf("session lifetime has no fixed duration — resolve its close/timeout event before calling ToTelegramUILifetime")
	case LifetimeInheritGroup:
		return telegramui.MessageLifetime{}, fmt.Errorf("inherit_group is not a resolved policy — call ResolveMessageLifetime first")
	default:
		return telegramui.MessageLifetime{}, fmt.Errorf("unknown lifetime mode %q", p.Mode)
	}
}
