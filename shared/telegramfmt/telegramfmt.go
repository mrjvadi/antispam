// Package telegramfmt implements plan 012 §12 Phase E item 1: a trusted-
// template renderer for Telegram's HTML parse_mode, so untrusted content
// (message text, usernames, note/filter content, rule-violation detail —
// anything that ultimately came from a Telegram user) can never inject an
// HTML tag or break out of one, regardless of what it contains.
//
// The model is deliberately narrow: a *format string* is always a trusted,
// developer-authored constant (typically from shared/locale's catalog,
// never built from user input), and every substituted argument is always a
// plain string that gets HTML-escaped before insertion. There is no way to
// call this package's exported functions and have raw, unescaped content
// end up in the output — that asymmetry (trusted structure, always-escaped
// content) is the whole safety property, not a general-purpose HTML
// sanitizer.
//
// Foundation only, per this project's established discipline: no
// production call site (action-worker's telegramclient.go, or any of the
// ActionSendMessage/Photo/Edit/Warn/AnswerCallback producers) uses this
// package yet. Migrating those is plan 012 Phase E items 2-6 — a separate,
// larger, staged rollout (additive v2 schema alongside legacy fields, per
// the master plan's own instruction), not bundled into this foundation.
package telegramfmt

import (
	"fmt"
	"strings"
)

// Telegram's own documented limits (core.telegram.org/bots/api#sendmessage
// / #senddocument / #inlinekeyboardbutton). MaxCallbackDataBytes is a byte
// limit, not a rune limit — Telegram enforces it on the wire encoding, so
// a multi-byte-heavy string (e.g. Persian) hits it at fewer runes than an
// ASCII one.
const (
	MaxMessageTextRunes  = 4096
	MaxCaptionRunes      = 1024
	MaxCallbackDataBytes = 64
)

// htmlEscaper matches exactly the three characters Telegram's HTML
// parse_mode requires escaped in text content: & < > (per Telegram's own
// docs — a much smaller, stricter subset than browser HTML; no need to
// escape quotes outside an attribute context, but Link below does that
// separately for the href value, which is an attribute context).
var htmlEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
)

// EscapeHTML escapes text for safe use as HTML content in a Telegram
// message. Every exported function in this package that accepts untrusted
// text routes it through this — there is no exported way to skip it.
func EscapeHTML(text string) string {
	return htmlEscaper.Replace(text)
}

// hrefEscaper additionally escapes the double-quote character, since a URL
// is placed inside a double-quoted HTML attribute (href="..."), where an
// unescaped quote would let content after it be interpreted as further
// attributes/markup rather than part of the URL.
var hrefEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
)

// Bold/Italic/Code wrap already-safe (escaped) content in the corresponding
// Telegram HTML tag. text is always treated as untrusted and escaped here
// — callers never pass pre-escaped or pre-tagged content into these.
func Bold(text string) string   { return "<b>" + EscapeHTML(text) + "</b>" }
func Italic(text string) string { return "<i>" + EscapeHTML(text) + "</i>" }
func Code(text string) string   { return "<code>" + EscapeHTML(text) + "</code>" }

// WrapHTML wraps innerHTML — content a caller has *already* rendered
// through this package (e.g. the output of Link, or another WrapHTML call)
// — in tag, without re-escaping it. This is the composition primitive
// Bold/Italic/Code deliberately don't provide (their own doc comment:
// "callers never pass pre-escaped or pre-tagged content into these"),
// needed when nesting one rendered fragment inside another — e.g. a link
// inside bold text (shared/telegramui's renderer, plan 029). Wrapping
// already-escaped content is exactly what Bold/Italic/Code already do
// internally, minus the escaping step; this does not weaken their
// contract, it names the one legitimate case they exclude by design.
// Never pass raw, unescaped user text to WrapHTML — that's what
// Bold/Italic/Code/EscapeHTML are for.
func WrapHTML(tag, innerHTML string) string {
	return "<" + tag + ">" + innerHTML + "</" + tag + ">"
}

// Link renders an <a> tag with both the visible text and the URL treated
// as untrusted — the URL is escaped for its attribute context (including
// the double-quote that would otherwise let it break out of href="..."),
// and the visible text is escaped for content context. This does not
// validate the URL's scheme; a caller wanting to reject non-http(s)
// schemes (e.g. a deliberately-crafted tg:// deep link) does that before
// calling Link — this function's only job is safe escaping, not policy.
func Link(text, url string) string {
	return fmt.Sprintf(`<a href="%s">%s</a>`, hrefEscaper.Replace(url), EscapeHTML(text))
}

// SafeFormat is an fmt.Sprintf-style formatter for a trusted format string
// (a developer-authored constant, typically from shared/locale — never
// built from user input) whose %s verbs are filled with args that are
// always HTML-escaped first. This is the "trusted template + typed plain
// args" primitive plan 012 §12 Phase E item 1 calls for: the structure
// (which tags appear, in what order) is fixed by format; the content
// (what a user actually typed) can never become structure, no matter what
// it contains.
func SafeFormat(format string, args ...string) string {
	escaped := make([]any, len(args))
	for i, a := range args {
		escaped[i] = EscapeHTML(a)
	}
	return fmt.Sprintf(format, escaped...)
}

// TruncateMessageText/TruncateCaption bound content to Telegram's own
// limits by rune count (not byte count — Telegram's sendMessage/caption
// limits are rune/character-based, unlike callback_data's byte-based
// limit below), truncating at a rune boundary so a multi-byte character is
// never split. ok reports whether truncation happened.
//
// This is bounded truncation only, not entity-safe chunking (splitting an
// over-limit HTML-formatted message into multiple sendMessage calls
// without breaking an open tag mid-split) — that needs a real tag-aware
// splitter and is a follow-up, not built this pass; every current call
// site's content is short, fixed-structure template output, not
// arbitrarily long user text, so plain truncation is the correct v1.
func TruncateMessageText(s string) (result string, truncated bool) {
	return truncateRunes(s, MaxMessageTextRunes)
}

func TruncateCaption(s string) (result string, truncated bool) {
	return truncateRunes(s, MaxCaptionRunes)
}

func truncateRunes(s string, max int) (string, bool) {
	runes := []rune(s)
	if len(runes) <= max {
		return s, false
	}
	return string(runes[:max]), true
}

// ValidateCallbackData enforces Telegram's byte-based (not rune-based)
// callback_data limit — a caller constructing callback_data (e.g.
// dispatcher's join-gate/panel schemes) should check this before sending
// a button, since Telegram rejects an oversized value outright.
func ValidateCallbackData(data string) error {
	if len(data) > MaxCallbackDataBytes {
		return fmt.Errorf("callback_data is %d bytes, exceeds the %d-byte limit", len(data), MaxCallbackDataBytes)
	}
	return nil
}
