package locale

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// rendercheck_test.go renders every catalog string with plausible arguments
// and inspects the result the way Telegram would.
//
// Written 2026-08-22 after a live report that "کل متن های ربات مشکل داره".
// Three separate defects had already reached users, and every one of them
// was invisible to the compiler because the template lives in JSON and the
// arguments live in Go:
//
//   - a wrong argument type rendered as "%!d(string=Mr Javadi)"
//   - a missing argument rendered as "%!s(BADINDEX)"
//   - a {mention} with no MentionValue rendered as the literal "{mention}"
//
// A fourth class does not corrupt the text but loses it entirely: Telegram
// parses these messages as HTML and rejects the whole send with 400
// "can't parse entities" if a tag is unbalanced — which looks, from the
// group's side, exactly like the bot ignoring you.
//
// This test does not know what any message *means*; it knows what a broken
// one looks like.

var (
	verbRE      = regexp.MustCompile(`%[-+# 0]*\d*(?:\.\d+)?(?:\[(\d+)\])?([a-zA-Z])`)
	htmlTagRE   = regexp.MustCompile(`</?([a-zA-Z][a-zA-Z0-9-]*)(?:\s[^>]*)?>`)
	leftoverRE  = regexp.MustCompile(`\{emoji:[a-zA-Z0-9_]+\}|\{mention\}`)
	telegramMax = 4096
)

// argsFor builds one plausible argument per verb the template uses, typed
// to match: %d/%v get a number, everything else a string.
func argsFor(tplRaw string) []any {
	// "%%" is a literal percent sign, not a verb.
	tpl := strings.ReplaceAll(tplRaw, "%%", "")

	// Walk the verbs in order, honouring explicit indices where present and
	// falling back to positional numbering where they are not — the same
	// rule fmt itself applies.
	kind := map[int]byte{}
	next := 1
	maxIdx := 0
	for _, m := range verbRE.FindAllStringSubmatch(tpl, -1) {
		idx := next
		if m[1] != "" {
			fmt.Sscanf(m[1], "%d", &idx)
		}
		kind[idx] = m[2][0]
		if idx > maxIdx {
			maxIdx = idx
		}
		next = idx + 1
	}

	args := make([]any, 0, maxIdx+1)
	for i := 1; i <= maxIdx; i++ {
		switch kind[i] {
		case 'd', 'v':
			args = append(args, int64(7))
		case 'f':
			args = append(args, 7.5)
		default:
			args = append(args, "x")
		}
	}
	for i := 0; i < strings.Count(tplRaw, mentionToken); i++ {
		args = append(args, Mention(12345, "Test User"))
	}
	return args
}

// unbalancedTag reports the first HTML tag that is opened and not closed
// (or closed and never opened), which is what makes Telegram reject a send.
func unbalancedTag(s string) string {
	void := map[string]bool{"br": true, "hr": true, "img": true}
	var stack []string
	for _, m := range htmlTagRE.FindAllStringSubmatch(s, -1) {
		name := strings.ToLower(m[1])
		if void[name] {
			continue
		}
		if strings.HasPrefix(m[0], "</") {
			if len(stack) == 0 {
				return "</" + name + "> with no opening tag"
			}
			if stack[len(stack)-1] != name {
				return "</" + name + "> closes <" + stack[len(stack)-1] + ">"
			}
			stack = stack[:len(stack)-1]
			continue
		}
		stack = append(stack, name)
	}
	if len(stack) > 0 {
		return "<" + stack[len(stack)-1] + "> is never closed"
	}
	return ""
}

func TestEveryCatalogStringRendersCleanly(t *testing.T) {
	langs := map[Lang]map[string]string{}
	for _, l := range []Lang{Fa, En} {
		catalogMu.RLock()
		c := catalog[l]
		catalogMu.RUnlock()
		if len(c) == 0 {
			t.Fatalf("catalog for %q is empty — the embedded locale files did not load", l)
		}
		langs[l] = c
	}

	for lang, cat := range langs {
		for key, tpl := range cat {
			out := T(lang, key, argsFor(tpl)...)

			if i := strings.Index(out, "%!"); i >= 0 {
				t.Errorf("%s[%q]: format error in rendered output — %s\n  template: %s",
					lang, key, excerpt(out, i), truncateTpl(tpl))
			}
			if m := leftoverRE.FindString(out); m != "" {
				t.Errorf("%s[%q]: %s survived into the output — it will be shown to the user literally\n  template: %s",
					lang, key, m, truncateTpl(tpl))
			}
			if bad := unbalancedTag(out); bad != "" {
				t.Errorf("%s[%q]: unbalanced HTML — %s.\n"+
					"  Telegram rejects the whole send with 400 \"can't parse entities\", "+
					"so this message never arrives.\n  template: %s",
					lang, key, bad, truncateTpl(tpl))
			}
			if len(out) > telegramMax {
				t.Errorf("%s[%q]: rendered length %d exceeds Telegram's %d-byte limit",
					lang, key, len(out), telegramMax)
			}
		}
	}
}

func excerpt(s string, at int) string {
	end := at + 40
	if end > len(s) {
		end = len(s)
	}
	return strings.ReplaceAll(s[at:end], "\n", "\\n")
}

func truncateTpl(s string) string {
	s = strings.ReplaceAll(s, "\n", "\\n")
	if len(s) > 110 {
		return s[:110] + "…"
	}
	return s
}
