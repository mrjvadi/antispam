package telegramui

import "fmt"

// UserResolutionState is plan 013 §6.3's exact enum — whether a UserRef's
// display fields could actually be resolved from Telegram at render time.
type UserResolutionState string

const (
	UserResolved       UserResolutionState = "resolved"
	UserDeleted        UserResolutionState = "deleted"
	UserUnknown        UserResolutionState = "unknown"
	UserPrivacyLimited UserResolutionState = "privacy_limited"
)

// UserRef identifies a user for display — UserID is the canonical
// identity; DisplayName/Username are presentation only (plan 013 §6.3:
// "UserID identity canonical است؛ display name و username صرفاً
// presentation هستند").
type UserRef struct {
	UserID      int64
	DisplayName SafePlainText
	Username    *SafeUsername
	State       UserResolutionState
}

// LocalizedText is a shared/locale catalog key + its SafeFormat-style
// named args — not resolved to actual text here (Plan 013 Phase C's job).
type LocalizedText struct {
	Key  string
	Args map[string]SafeValue
}

// InlineGroup wraps a run of InlineNodes that share one inline style
// (e.g. bold) — a minimal wrapper this pass, not a full nested-style tree.
type InlineGroup struct {
	Nodes []InlineNode
}

// SafeCode is text known safe to render as inline code — same
// length/non-emptiness contract as SafePlainText, kept as its own type so
// a caller can't hand code text where plain display text was meant.
type SafeCode struct{ s string }

func NewSafeCode(s string) (SafeCode, error) {
	if s == "" {
		return SafeCode{}, fmt.Errorf("telegramui: code text must not be empty")
	}
	return SafeCode{s: s}, nil
}
func (c SafeCode) String() string { return c.s }
func (SafeCode) safeValue()       {}

// SafeURLRef pairs a SafeURL with the display text a renderer should show
// for it — kept distinct from a plain SafeURL (used for button actions)
// since inline body text needs both the URL and its visible label.
type SafeURLRef struct {
	URL  SafeURL
	Text SafePlainText
}

// LocalizedDateTime is a Unix timestamp plus which shared/locale format
// key should render it — actual formatting is Phase C's job.
type LocalizedDateTime struct {
	Unix      int64
	FormatKey string
}

// LogicalEmojiName is a logical asset name for a premium custom emoji —
// never a raw custom emoji ID directly in a node (plan 013 §6.2's same
// rule as ButtonSpec.Icon). Resolving a name to an actual emoji ID/
// Unicode fallback is Plan 013 Phase G's job (premium emoji theme).
type LogicalEmojiName string

// InlineNode is plan 013 §6.3's exact tagged-union shape for rich body
// text — a renderer (item 3, deferred) turns a []InlineNode into actual
// HTML/entities once. Exactly one field should be set per node (the same
// "exactly one" discipline as ButtonAction), left to a future renderer's
// own validation once it exists, since nothing constructs InlineNodes in
// production yet.
type InlineNode struct {
	Text       *LocalizedText
	Bold       *InlineGroup
	Code       *SafeCode
	User       *UserRef
	URL        *SafeURLRef
	DateTime   *LocalizedDateTime
	EmojiAsset *LogicalEmojiName
}
