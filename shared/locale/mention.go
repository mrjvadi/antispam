package locale

import (
	"fmt"
	"html"
	"strconv"
	"strings"
)

// mention.go adds the {mention} catalog token — a user reference the
// locale layer renders, instead of every template hand-writing the anchor.
//
// Why it exists. Templates used to spell the mention out themselves:
//
//	"کاربر <a href=\"tg://user?id=%[1]d\">%[2]s</a> بن شد."
//
// which makes every user reference two positional arguments that must stay
// in the right order across two files — a JSON catalog and a Go call site
// with no compile-time link between them. On 2026-08-21 a catalog rewrite
// added that second argument to ~40 templates whose call sites still passed
// one, and Go's fmt does not fail on a mismatch; it renders it and sends it,
// so live users saw "%!s(BADINDEX)" and "%!d(string=Mr Javadi)".
//
// With {mention} a user is one argument, the ordering hazard is gone, and
// the catalog no longer carries raw tg:// markup that a translator could
// break.
//
// Ordering: mentions are substituted AFTER fmt.Sprintf, exactly like
// {emoji:name}. A display name is user-controlled and may contain a '%',
// which Sprintf would otherwise misread as a verb. The token itself
// contains no '%' and so passes through Sprintf untouched.

// mentionToken is the catalog spelling.
const mentionToken = "{mention}"

// MentionValue is a user reference passed as a T/TSafeHTML argument. Build
// one with Mention; it is matched by type, not by position, and removed
// from the argument list before formatting.
type MentionValue struct {
	ID   int64
	Name string
}

// Mention builds a user reference for a {mention} token.
//
// An empty name falls back to the numeric id — which is exactly what these
// messages displayed before they had a name at all, so an unresolvable user
// degrades to the old rendering rather than to an empty link.
func Mention(id int64, name string) MentionValue {
	return MentionValue{ID: id, Name: strings.TrimSpace(name)}
}

// String renders the Telegram inline mention. The display name is
// HTML-escaped: it comes from a Telegram profile and can contain '<' or
// '&', which would otherwise corrupt the surrounding HTML message (or be
// used to inject markup into it).
func (m MentionValue) String() string {
	name := m.Name
	if name == "" {
		name = strconv.FormatInt(m.ID, 10)
	}
	return fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, m.ID, html.EscapeString(name))
}

// splitMentionArgs removes MentionValue arguments from args, preserving the
// order they were passed in. The remainder keeps its relative order, so the
// template's %-verbs number only the non-mention arguments.
func splitMentionArgs(args []any) (mentions []MentionValue, rest []any) {
	for _, a := range args {
		if m, ok := a.(MentionValue); ok {
			mentions = append(mentions, m)
			continue
		}
		rest = append(rest, a)
	}
	return mentions, rest
}

// expandMentions replaces each {mention} token with the next mention, in
// order.
//
// A token with no mention left to fill it is left as the literal
// "{mention}" rather than being silently dropped — the same choice
// expandEmojiPlaceholders makes for an unknown emoji name, and for the same
// reason: a visible token in one message is a bug report, while a silently
// missing user reference is a message that reads fine and says the wrong
// thing.
func expandMentions(s string, mentions []MentionValue) string {
	if len(mentions) == 0 || !strings.Contains(s, mentionToken) {
		return s
	}
	var b strings.Builder
	i := 0
	for {
		idx := strings.Index(s, mentionToken)
		if idx < 0 || i >= len(mentions) {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:idx])
		b.WriteString(mentions[i].String())
		s = s[idx+len(mentionToken):]
		i++
	}
}

// CountMentionTokens reports how many {mention} tokens a template contains.
// Used by the call-site arity guard in the root module's
// localeargs_test.go, which has to know that each token consumes one
// argument that the template's %-verbs do not number.
func CountMentionTokens(tmpl string) int {
	return strings.Count(tmpl, mentionToken)
}

// PlainName is the mention's display text with no markup — the name, or the
// numeric id when no name is known.
func (m MentionValue) PlainName() string {
	if m.Name == "" {
		return strconv.FormatInt(m.ID, 10)
	}
	return m.Name
}

// expandMentionsPlain is expandMentions for inline-keyboard button labels,
// which Telegram renders as plain strings with no entity support: an anchor
// tag there would be shown to the user literally, so only the name goes in.
func expandMentionsPlain(s string, mentions []MentionValue) string {
	if len(mentions) == 0 || !strings.Contains(s, mentionToken) {
		return s
	}
	var b strings.Builder
	i := 0
	for {
		idx := strings.Index(s, mentionToken)
		if idx < 0 || i >= len(mentions) {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:idx])
		b.WriteString(mentions[i].PlainName())
		s = s[idx+len(mentionToken):]
		i++
	}
}
