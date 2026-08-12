// Package inputguard implements plan 012 §6.1's syntactic/semantic
// validation and Unicode-view layer. It owns none of the other three
// concerns Plan 012 explicitly keeps separate — canonicalization for
// detection, redaction for confidentiality, and output encoding for a
// destination are each somebody else's job (shared/safeobs,
// shared/telegramfmt — not built this pass, see plan 012 §6.2/§6.3). This
// package answers exactly one question: is this field's raw value
// well-formed and within its bounds, and what does it look like from a
// detection-only point of view?
//
// inputguard has no business-moderation-rule concept and never produces a
// Telegram action — a Violation here is a structural/syntactic finding
// ("too long", "invalid UTF-8", "bidi override present"), not a spam
// verdict.
package inputguard

// FieldKind names which policy applies — the same raw text can be valid
// for one field and invalid for another (e.g. a 4000-byte string is a
// normal MessageText but an absurd Username).
type FieldKind string

const (
	FieldMessageText  FieldKind = "message_text"
	FieldName         FieldKind = "name"
	FieldUsername     FieldKind = "username"
	FieldTitle        FieldKind = "title"
	FieldCommandArg   FieldKind = "command_arg"
	FieldURL          FieldKind = "url"
	FieldCallbackData FieldKind = "callback_data"
	FieldReason       FieldKind = "reason"
	FieldTriggerWord  FieldKind = "trigger_word"
)

// RiskFlag is a structural/Unicode observation about a Text value — never
// itself a moderation verdict; a caller's policy decides what, if
// anything, to do about a flag for a given FieldKind.
type RiskFlag string

const (
	FlagInvalidUTF8     RiskFlag = "invalid_utf8"
	FlagBidiControl     RiskFlag = "bidi_control"
	FlagControlChar     RiskFlag = "control_char"
	FlagZeroWidth       RiskFlag = "zero_width"
	FlagExcessCombining RiskFlag = "excess_combining"
	FlagSecretLike      RiskFlag = "secret_like"
	FlagOverLength      RiskFlag = "over_length"
)

// Violation is one structural finding — Limit/Actual are only meaningful
// for length-shaped codes (0 otherwise).
type Violation struct {
	Field  FieldKind
	Code   string
	Limit  int
	Actual int
}

// fieldPolicy is one FieldKind's bounds — baseline numbers from plan 012
// §7's field table, explicitly marked there as needing verification
// against the official Bot API docs and real corpus before being treated
// as authoritative; kept here as a single source so that re-verification
// only has to change one place.
type fieldPolicy struct {
	maxBytes int
	maxRunes int
}

var policies = map[FieldKind]fieldPolicy{
	FieldMessageText:  {maxBytes: 4096 * 4, maxRunes: 4096}, // Bot API's own sendMessage cap, generous byte headroom for multi-byte runes
	FieldName:         {maxBytes: 256, maxRunes: 128},
	FieldUsername:     {maxBytes: 64, maxRunes: 32},
	FieldTitle:        {maxBytes: 512, maxRunes: 256},
	FieldCommandArg:   {maxBytes: 4096, maxRunes: 2048},
	FieldURL:          {maxBytes: 2048, maxRunes: 2048},
	FieldCallbackData: {maxBytes: 64, maxRunes: 64}, // Bot API's hard byte cap
	FieldReason:       {maxBytes: 1024, maxRunes: 512},
	FieldTriggerWord:  {maxBytes: 128, maxRunes: 64},
}

func policyFor(kind FieldKind) fieldPolicy {
	if p, ok := policies[kind]; ok {
		return p
	}
	// An unregistered FieldKind fails closed to a conservative default
	// rather than silently having no limit at all.
	return fieldPolicy{maxBytes: 1024, maxRunes: 512}
}
