// Package telegramui implements plan 013 §6's typed UI vocabulary (Phase
// B, plan 027 sub-step 1 of that phase's 9-item list — see plan 027 for
// exactly which items this covers and which are deliberately deferred).
// Every exported type here exists to make "this value already passed its
// safety check" a property the type system enforces, not something a
// caller has to remember to do separately — matching plan 013 §6.3's own
// instruction: "service نباید برای user/link/code تکهٔ HTML با
// fmt.Sprintf بسازد."
//
// Foundation only: no renderer, no legacy adapter, no service imports
// this package yet. It reuses shared/telegramfmt's existing escaping/limit
// primitives (Plan 012 Phase E) rather than duplicating them.
package telegramui

import (
	"fmt"
	"net/url"
	"regexp"
	"unicode/utf8"

	"github.com/mrjvadi/antispamV2/shared/telegramfmt"
)

// SafeValue is satisfied by every Safe* type in this package — ButtonSpec's
// Args map can only ever hold an already-validated value, never a raw
// string smuggled in without going through one of these constructors.
type SafeValue interface {
	safeValue()
}

// SafePlainText is text known to be non-empty and within Telegram's
// message-text rune limit — no escaping is implied (that's the
// renderer's job, item 3, not built this pass); this type only certifies
// length/non-emptiness.
type SafePlainText struct{ s string }

func NewSafePlainText(s string) (SafePlainText, error) {
	if s == "" {
		return SafePlainText{}, fmt.Errorf("telegramui: plain text must not be empty")
	}
	if n := utf8.RuneCountInString(s); n > telegramfmt.MaxMessageTextRunes {
		return SafePlainText{}, fmt.Errorf("telegramui: plain text is %d runes, exceeds MaxMessageTextRunes %d", n, telegramfmt.MaxMessageTextRunes)
	}
	return SafePlainText{s: s}, nil
}
func (t SafePlainText) String() string { return t.s }
func (SafePlainText) safeValue()       {}

// SafeURL is a URL known to parse and use an allowed scheme
// (http/https/tg — Telegram's own deep-link scheme).
type SafeURL struct{ s string }

func NewSafeURL(s string) (SafeURL, error) {
	u, err := url.Parse(s)
	if err != nil {
		return SafeURL{}, fmt.Errorf("telegramui: not a valid URL: %w", err)
	}
	switch u.Scheme {
	case "http", "https", "tg":
	default:
		return SafeURL{}, fmt.Errorf("telegramui: URL scheme %q is not allowed (want http/https/tg)", u.Scheme)
	}
	return SafeURL{s: s}, nil
}
func (u SafeURL) String() string { return u.s }
func (SafeURL) safeValue()       {}

// SafeCopyText is text safe to hand to a Telegram "copy to clipboard"
// button — same length/non-emptiness rule as SafePlainText, kept as a
// distinct type so a caller can't accidentally pass display text where
// copy text was meant, or vice versa.
type SafeCopyText struct{ s string }

func NewSafeCopyText(s string) (SafeCopyText, error) {
	if s == "" {
		return SafeCopyText{}, fmt.Errorf("telegramui: copy text must not be empty")
	}
	if n := utf8.RuneCountInString(s); n > telegramfmt.MaxMessageTextRunes {
		return SafeCopyText{}, fmt.Errorf("telegramui: copy text is %d runes, exceeds MaxMessageTextRunes %d", n, telegramfmt.MaxMessageTextRunes)
	}
	return SafeCopyText{s: s}, nil
}
func (t SafeCopyText) String() string { return t.s }
func (SafeCopyText) safeValue()       {}

// usernameRe matches Telegram's own username rules: 5-32 characters,
// alphanumeric plus underscore, must start with a letter.
var usernameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{4,31}$`)

// SafeUsername is a Telegram @username known to match Telegram's own
// username character/length rules — the "@" prefix is not part of the
// stored value.
type SafeUsername struct{ s string }

func NewSafeUsername(s string) (SafeUsername, error) {
	if !usernameRe.MatchString(s) {
		return SafeUsername{}, fmt.Errorf("telegramui: %q is not a valid Telegram username (5-32 chars, letters/digits/underscore, must start with a letter)", s)
	}
	return SafeUsername{s: s}, nil
}
func (u SafeUsername) String() string { return u.s }
func (SafeUsername) safeValue()       {}

// CallbackRef wraps callback_data already known to fit Telegram's 64-byte
// limit — reuses telegramfmt.ValidateCallbackData (Plan 012 Phase E)
// rather than re-implementing the byte-vs-rune distinction it already
// gets right.
type CallbackRef struct{ s string }

func NewCallbackRef(s string) (CallbackRef, error) {
	if err := telegramfmt.ValidateCallbackData(s); err != nil {
		return CallbackRef{}, fmt.Errorf("telegramui: %w", err)
	}
	return CallbackRef{s: s}, nil
}
func (c CallbackRef) String() string { return c.s }
func (CallbackRef) safeValue()       {}

// SafeWebApp wraps a Web App URL — a thin alias over SafeURL this pass;
// full Web App integration (query params, init data validation) is Plan
// 013 Phase J's own separate child plan, not guessed at here.
type SafeWebApp struct{ URL SafeURL }

func (SafeWebApp) safeValue() {}

// SafeInt64 wraps a plain integer for use as a Resolver arg (e.g. a Unix
// timestamp) — every int64 is already safe to interpolate (it can't carry
// markup or break HTML structure the way a string can), so unlike the
// other Safe* types this has no fallible constructor: NewSafeInt64 always
// succeeds, kept as a function for construction-site symmetry with the
// other Safe* types.
type SafeInt64 struct{ n int64 }

func NewSafeInt64(n int64) SafeInt64 { return SafeInt64{n: n} }
func (s SafeInt64) Int64() int64     { return s.n }
func (SafeInt64) safeValue()         {}
