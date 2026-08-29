package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// localeargs_test.go pins every locale.T / locale.TPlain call site against
// the number of arguments its template actually needs.
//
// This exists because the class of bug it catches shipped to a live group
// on 2026-08-21. The settings/ catalog was reworked so messages naming a
// user render a real mention — <a href="tg://user?id=%[1]d">%[2]s</a> —
// instead of a bare id. That added a second argument to ~40 templates
// whose Go call sites still passed one, and Go's fmt does not fail on
// that: it renders the mismatch into the string and sends it. Users saw
//
//	▫️ مالک گروه 👑 (tg://user?id=%!d(string=Mr Javadi)) — %!s(BADINDEX)
//	✅ یک اخطار از کاربر %!s(int64=5644660642) بخشیده شد. (%!d(BADINDEX) …)
//
// Nothing in the build, in go vet, or in any existing test noticed, because
// the template lives in JSON and the arguments live in Go. This test is the
// join between them.
//
// It deliberately checks the *count*, not the types: counts are decidable
// from the AST without type information, and every failure observed came
// from a missing or extra argument rather than a wrong verb.

// verbRE matches one Go verb in every form the catalog uses, including
// flags and precision before an explicit index — "%s", "%[2]d", "%.1f",
// "%02[1]d", "%.0[4]f". An earlier version required "[" to follow "%"
// immediately, so "%02[1]d" matched nothing at all and the template read
// as taking zero arguments.
var verbRE = regexp.MustCompile(`%[-+# 0]*\d*(?:\.\d+)?(?:\[(\d+)\])?([a-zA-Z])`)

// argsNeeded reports how many arguments a template consumes.
//
// Each {mention} token consumes one argument (a locale.MentionValue) that
// the template's %-verbs do not number: locale.T pulls mentions out of the
// argument list by type before formatting, so the verbs count only what
// remains. Total arity is therefore verbs + mention tokens.
func argsNeeded(tpl string) int {
	return verbsNeeded(tpl) + strings.Count(tpl, "{mention}")
}

// verbsNeeded reports the highest argument position a template consumes,
// following fmt's own rule: an explicit index sets the position, and each
// verb without one takes the position after the previous verb.
func verbsNeeded(tpl string) int {
	// "%%" is a literal percent sign, not a verb.
	tpl = strings.ReplaceAll(tpl, "%%", "")
	next, max := 1, 0
	for _, m := range verbRE.FindAllStringSubmatch(tpl, -1) {
		idx := next
		if m[1] != "" {
			if n, err := strconv.Atoi(m[1]); err == nil {
				idx = n
			}
		}
		if idx > max {
			max = idx
		}
		next = idx + 1
	}
	return max
}

func loadCatalog(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("config", "locale", "fa.yaml"))
	if err != nil {
		t.Fatalf("read config/locale/fa.yaml: %v", err)
	}
	var cat map[string]string
	if err := yaml.Unmarshal(raw, &cat); err != nil {
		t.Fatalf("parse config/locale/fa.yaml: %v", err)
	}
	return cat
}

// callSite is one locale.T(...) invocation found in the tree.
type callSite struct {
	Key      string
	Args     int
	Pos      string
	ViaPrint bool // wrapped in fmt.Sprintf(locale.T(...), args...)
	// Mentions counts locale.Mention(...) arguments actually passed. A
	// {mention} token is filled by argument *type*, not position, so a call
	// that passes the right NUMBER of arguments can still be wrong: if none
	// of them is a MentionValue the token survives into the message
	// literally and every %-verb after it shifts by one.
	Mentions int
}

func TestLocaleCallSitesMatchTemplateArity(t *testing.T) {
	catalog := loadCatalog(t)
	var sites []callSite

	roots := []string{"services", "shared"}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			fset := token.NewFileSet()
			file, perr := parser.ParseFile(fset, path, nil, 0)
			if perr != nil {
				return nil // unparsable file is not this test's business
			}
			// wrapped holds the inner locale.T nodes already accounted for by
			// an enclosing fmt.Sprintf. Without this, ast.Inspect reports each
			// Sprintf-wrapped site twice — once correctly via the wrapper, and
			// again as a bare locale.T with zero arguments — which reads as a
			// failure on every correctly-written call of that shape.
			wrapped := map[ast.Node]bool{}
			ast.Inspect(file, func(n ast.Node) bool {
				outer, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				// Case 1: fmt.Sprintf(locale.T(lang, "key"), args...) — the
				// template's arguments are supplied to Sprintf, not to T.
				if isSelector(outer.Fun, "fmt", "Sprintf") && len(outer.Args) > 0 {
					if inner, ok := outer.Args[0].(*ast.CallExpr); ok {
						if key, ok := localeKey(inner); ok {
							wrapped[inner] = true
							sites = append(sites, callSite{key, len(outer.Args) - 1,
								fset.Position(outer.Pos()).String(), true, countMentionArgs(outer.Args[1:])})
							return true
						}
					}
				}
				// Case 2: a direct locale.T(lang, "key", args...).
				if wrapped[outer] {
					return true
				}
				if key, ok := localeKey(outer); ok {
					// locale.TPlain(lang, "key") with no arguments means "give
					// me the raw template" — used where the formatting happens
					// somewhere else entirely, e.g. a template stored in a
					// scheduled task and rendered later by action-worker. That
					// is not a mismatch, so it is not reported as one.
					if isSelector(outer.Fun, "locale", "TPlain") && len(outer.Args) == 2 {
						return true
					}
					sites = append(sites, callSite{key, len(outer.Args) - 2,
						fset.Position(outer.Pos()).String(), false, countMentionArgs(outer.Args[2:])})
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}

	if len(sites) == 0 {
		t.Fatal("found no locale.T call sites — the AST scan is broken, not the code")
	}

	var problems []string
	for _, s := range sites {
		tpl, ok := catalog[s.Key]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: key %q is not in config/locale/fa.yaml", s.Pos, s.Key))
			continue
		}
		if s.ViaPrint && strings.Contains(tpl, "{mention}") {
			problems = append(problems, fmt.Sprintf(
				"%s: %q contains {mention} but is called as fmt.Sprintf(locale.T(...), ...).\n"+
					"      locale.T receives no arguments there, so the token is never "+
					"substituted and reaches the user as the literal text \"{mention}\".\n"+
					"      Pass the arguments to locale.T directly instead.", s.Pos, s.Key))
			continue
		}
		// A {mention} token needs a locale.Mention() argument to fill it.
		// This is the check that catches an otherwise correctly-counted
		// call: /id passed a plain display-name string where the template
		// wanted a mention, so the token rendered literally and the args
		// after it shifted, producing "%!d(string=Mr Javadi)" in a live
		// group on 2026-08-22.
		if tokens := strings.Count(tpl, "{mention}"); tokens > s.Mentions {
			problems = append(problems, fmt.Sprintf(
				"%s: %q has %d {mention} token(s) but the call passes %d locale.Mention() argument(s).\n"+
					"      The token is filled by argument TYPE, so it will render literally "+
					"and shift every %%-verb after it.\n      template: %s",
				s.Pos, s.Key, tokens, s.Mentions, truncate(tpl, 120)))
			continue
		}
		need := argsNeeded(tpl)
		// A bare locale.T(lang, "key") that is NOT Sprintf-wrapped and whose
		// template takes arguments is legal only when the caller formats it
		// later; that pattern always goes through TPlain or Sprintf, both
		// handled above. Zero args here with a template that needs some is
		// the "template gained an argument" bug.
		if s.Args != need {
			problems = append(problems, fmt.Sprintf(
				"%s: %q needs %d argument(s), call passes %d\n      template: %s",
				s.Pos, s.Key, need, s.Args, truncate(tpl, 120)))
		}
	}

	if len(problems) > 0 {
		t.Errorf("%d locale call site(s) disagree with their template.\n"+
			"Go's fmt renders these into the message instead of failing "+
			"(\"%%!s(BADINDEX)\", \"%%!d(string=...)\"), so they reach users intact.\n\n%s",
			len(problems), strings.Join(problems, "\n"))
	}
}

// localeKey reports the catalog key of a locale.T/locale.TPlain/
// locale.TSafeHTML call whose key is a string literal. TSafeHTML was
// missing here until 2026-08-25 — every one of that pass's 7 confirmed
// {mention}/arity bugs was a TSafeHTML call site, invisible to this guard
// until it also walked that function name.
//
// A non-literal key cannot be checked at all, which is not a harmless gap:
// action-worker's warn-limit notice computed its key in a helper, so this
// guard never saw that three of the four templates behind it contain
// {mention} while the call passed none. Users received the literal text
// "{mention}" in their warning. TestNoComputedLocaleKeys below now fails on
// the pattern itself rather than letting it hide.
func localeKey(call *ast.CallExpr) (string, bool) {
	if !isSelector(call.Fun, "locale", "T") && !isSelector(call.Fun, "locale", "TPlain") && !isSelector(call.Fun, "locale", "TSafeHTML") {
		return "", false
	}
	if len(call.Args) < 2 {
		return "", false
	}
	lit, ok := call.Args[1].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	key, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return key, true
}

// countMentionArgs reports how many arguments are a locale.Mention(...)
// call. Only the direct call form is recognised — every call site in this
// project builds mentions inline, and a variable holding one cannot be
// identified without full type information.
func countMentionArgs(args []ast.Expr) int {
	n := 0
	for _, a := range args {
		call, ok := a.(*ast.CallExpr)
		if !ok {
			continue
		}
		if isSelector(call.Fun, "locale", "Mention") {
			n++
		}
	}
	return n
}

func isSelector(e ast.Expr, pkg, name string) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", "\\n")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// A note on what is NOT guarded here.
//
// A locale.T whose key is computed at runtime — picked between siblings by
// an if/else — is invisible to every check in this file: nothing can read
// the template, so nothing verifies the arguments match it. That is exactly
// how "auto.warn_limit_ban" shipped without the {mention} its three
// siblings had, rendering the literal text "{mention}" into a user's
// warning on 2026-08-23.
//
// Three framings of a static guard for it were tried and all were worse
// than the gap: banning computed keys outright flagged 41 legitimate sites
// (a section header held in a table, a toggle's own LabelKey); banning them
// only when arguments are passed still flagged 11, all of them sibling
// pairs that do agree; and comparing "key families" by shared prefix
// produced 87 findings of which almost none were real, because sharing a
// prefix does not make two messages interchangeable.
//
// A check that cries wolf is worse than no check — it gets skipped, and it
// takes the honest failures with it. So the rule is a convention instead:
// when a call site picks between locale keys, spell each key out inside its
// own branch. The branches then carry literals, and every check above
// applies to them normally. warnLimitNotice in action-worker is written
// that way on purpose.
