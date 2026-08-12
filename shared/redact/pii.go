// pii.go implements plan 011 §14.1's minimal redaction rule list — pure
// text-transformation functions with no side effects, meant to run on any
// message text before it's ever aggregated, cached, or sent to an AI
// provider (Plan 011 Phases C onward, not built yet — this is foundation
// only, zero call sites). These are heuristic, pattern-based redactors,
// not an exhaustive PII detector — §14.1 itself scopes the rule list this
// narrowly (URL/invite/username/contact/long-number patterns plus
// zero-width normalization), not general-purpose PII/NER detection.
package redact

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// invisibleRe mirrors services/message-analyzer/msganalyzer/analyzer.go's
// (and normalizer.go's own, which already mirrors analyzer.go's) identical
// pattern — the same established duplication precedent already in this
// codebase for a small regex two packages that can't import each other
// both need. shared/redact can't import a service package, so this is a
// third, deliberate copy, not a new kind of drift.
var invisibleRe = regexp.MustCompile(`[\x{200B}-\x{200F}\x{FEFF}\x{00AD}]`)

// NormalizeInvisible strips zero-width/invisible characters — §14.1's
// "zero-width normalization قبل از secret detector" — so a pattern can't
// be hidden from the rules below by interspersing invisible characters.
func NormalizeInvisible(s string) string {
	return invisibleRe.ReplaceAllString(s, "")
}

var (
	tgInviteRe = regexp.MustCompile(`(?i)\b(?:https?://)?(?:t\.me|telegram\.me)/(?:joinchat/|\+)\S+`)
	urlRe      = regexp.MustCompile(`(?i)\b(https?)://\S+`)
	emailRe    = regexp.MustCompile(`\b[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}\b`)
	cardLikeRe = regexp.MustCompile(`\b(?:\d[ \-]?){13,19}\b`)
	phoneRe    = regexp.MustCompile(`\+?\d(?:[\d\-\s]{6,14}\d)`)
	usernameRe = regexp.MustCompile(`@[A-Za-z0-9_]{5,32}\b`)
	longNumRe  = regexp.MustCompile(`\b\d{6,}\b`)
)

// TelegramInvites replaces t.me/telegram.me invite links with <TG_INVITE>.
// Must run before URLs (see All) — otherwise the generic URL rule would
// consume the same link first under the less specific <URL:...> tag.
func TelegramInvites(s string) string {
	return tgInviteRe.ReplaceAllString(s, "<TG_INVITE>")
}

// URLs replaces http(s) URLs with <URL:scheme> — scheme/domain *category*,
// never the domain itself (§14.1: "URL به scheme/domain category"). Bare,
// schemeless domain mentions ("example.com" with no protocol) are not
// matched — detecting those reliably in free-form multilingual text
// without a high false-positive rate (e.g. Persian sentence-final
// abbreviations) is out of this heuristic pass's scope.
func URLs(s string) string {
	return urlRe.ReplaceAllStringFunc(s, func(m string) string {
		scheme := urlRe.FindStringSubmatch(m)[1]
		return "<URL:" + strings.ToLower(scheme) + ">"
	})
}

// Contacts replaces email addresses, card-like digit sequences (13-19
// digits, optionally grouped), and phone-like digit sequences with
// <EMAIL>/<CARD>/<PHONE> respectively. Order matters internally: email
// first (most specific pattern), then card-like (longer digit runs), then
// phone (shorter) — so a card number is never first partially consumed by
// the phone pattern.
func Contacts(s string) string {
	s = emailRe.ReplaceAllString(s, "<EMAIL>")
	s = cardLikeRe.ReplaceAllString(s, "<CARD>")
	s = phoneRe.ReplaceAllString(s, "<PHONE>")
	return s
}

// Usernames replaces @handle mentions with <USERNAME>. Must run after
// Contacts (see All) — an email's domain segment can otherwise look like
// "@word" to this pattern once the email's own "@" is reached.
func Usernames(s string) string {
	return usernameRe.ReplaceAllString(s, "<USERNAME>")
}

// LongNumbers replaces any remaining bare digit run of 6+ digits (tracking
// IDs, order numbers, etc. not already caught by Contacts) with <NUMBER>.
// Run last (see All) — anything that was going to be tagged more
// specifically (<CARD>/<PHONE>) has already been replaced by the time this
// runs.
func LongNumbers(s string) string {
	return longNumRe.ReplaceAllString(s, "<NUMBER>")
}

// All applies every rule above in the one order that avoids one rule
// mangling a pattern a more specific, later rule was meant to catch:
// invisible-character normalization, then invite links (before generic
// URLs), then URLs, then contacts (email/card/phone), then usernames
// (after contacts, so an email's domain isn't mistaken for a username),
// then any remaining long digit run.
func All(s string) string {
	s = NormalizeInvisible(s)
	s = TelegramInvites(s)
	s = URLs(s)
	s = Contacts(s)
	s = Usernames(s)
	s = LongNumbers(s)
	return s
}

// Truncate bounds text to at most maxRunes runes (rune-safe, never split
// mid-codepoint) — §14.1's "sample length and total rune count hard
// bounded." maxRunes <= 0 returns s unchanged (no bound requested).
func Truncate(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}
