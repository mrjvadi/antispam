// Package parser turns a command's raw argument text into named, typed
// values, driven entirely by the command definition's own `arguments:`
// list (name/type/required/consume_rest) — this is the actual new piece
// Phase 0 introduces (see the plan's own "Target architecture" section):
// every hand-rolled first-token splitter this project has (settitle,
// scheduledpost, ...) can eventually be replaced by one generic parser
// driven by config instead of Go code, one command at a time.
//
// Phase 0 scope: ban's own two arguments (an optional "duration" and an
// optional consume_rest "reason"). This package does NOT decide the
// number of seconds fed to a live moderation action — that number still
// comes from the existing, unmodified
// services/command-handler/cmdhandler.ParseDuration (already exported),
// wired in by the executor as a dependency, so the actual Telegram-facing
// behavior is byte-identical to before this package existed. What this
// package's own "duration" type handler produces is used for the new
// pipeline's own parsing/validation path and its tests — see the
// package's own doc comment on why the two aren't the same function call.
package parser

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/enumwords"
)

// ArgType is one of the built-in argument type handlers this package
// knows how to parse. New types are added here, not by inventing a
// scripting language — matches the plan's explicit "a small interface,
// not a scripting language" framing for the executor, applied the same
// way to the parser.
type ArgType string

const (
	ArgDuration ArgType = "duration"
	ArgText     ArgType = "text"
	ArgInteger  ArgType = "integer"
)

// ArgSpec mirrors one entry of a command definition's `arguments:` list.
// Defined here (not in shared/commandengine/registry) so registry can
// depend on parser without parser ever needing to depend back on
// registry — see registry.Definition.Arguments, which is typed directly
// as []ArgSpec.
type ArgSpec struct {
	Name        string  `yaml:"name"`
	Type        ArgType `yaml:"type"`
	Required    bool    `yaml:"required"`
	ConsumeRest bool    `yaml:"consume_rest"`
}

// Values is the parsed result: argument name -> raw string value. A
// missing key means an optional argument that wasn't present in the raw
// text; callers convert further per-type as needed (e.g. duration seconds
// via the existing cmdhandler.ParseDuration, not this package — see the
// package doc comment).
type Values map[string]string

// durationTokenRE recognizes a compact "<digits><unit-word>" token (e.g.
// "2h", "5دقیقه") with no separator — mirrors, but does not call,
// cmdhandler.parseDuration's own equivalent regex. Duplicated deliberately
// rather than shared: the real function lives in
// services/command-handler/cmdhandler (a downstream service module), and
// pulling it down into shared would mean either an import cycle (shared
// cannot depend on a service) or moving splitCommandArgs/parseDuration and
// every one of their ~10 other call sites (mute, lottery, invite links,
// emergency mode, scheduled posts, warn settings, VIPs, global admin) into
// shared in this one pass — a much larger, riskier refactor than Phase 0's
// mandate ("do NOT attempt to migrate any command other than ban... every
// other command must be provably unaffected"). See the Phase 0 report for
// the full reasoning; a future phase can do that extraction once more than
// one command actually needs to share it.
var durationTokenRE = regexp.MustCompile(`^(\d+)([a-zA-Z\p{Arabic}]+)$`)

// durationUnitSeconds mirrors cmdhandler's own table (permissions.go) —
// see durationTokenRE's doc comment for why this is a deliberate,
// commented duplication rather than a shared call.
var durationUnitSeconds = map[string]int{
	"second": 1,
	"minute": 60,
	"hour":   3600,
	"day":    86400,
	"week":   604800,
	"month":  2592000,
	"year":   31536000,
}

// looksLikeDuration reports whether tok (already digit-normalized) is
// recognizable as a duration on its own: a bare positive integer (bare
// number = minutes, matching this project's existing Persian command UX)
// or a compact "<n><unit>" token.
func looksLikeDuration(tok string) (seconds int, ok bool) {
	if n, err := strconv.Atoi(tok); err == nil && n > 0 {
		return n * 60, true
	}
	if m := durationTokenRE.FindStringSubmatch(tok); len(m) == 3 {
		if unit, resolved := enumwords.Resolve("duration_unit", strings.ToLower(m[2])); resolved {
			n, _ := strconv.Atoi(m[1])
			return n * durationUnitSeconds[unit], true
		}
	}
	return 0, false
}

// Parse extracts each declared argument from raw, in order. Duration
// arguments are peeled off wherever a duration-shaped token appears among
// the remaining words (order-independent, matching this project's
// existing "duration and target can appear in either order" UX — see
// commandargs.go's own doc comment for the live bug that requirement
// fixed); a bare number immediately followed by a separate duration-unit
// word ("۳ ساعت") is consumed as one two-token duration too. Everything
// else is left for a later consume_rest text argument, which must be the
// final entry in specs and takes whatever remains verbatim (trimmed).
//
// A required argument that's genuinely absent is reported as an error;
// Phase 0's executor treats every ban argument as optional (matching
// today's behavior, where a bare "/ban" with a target is perfectly
// valid), so this path exists for correctness/tests, not because ban
// exercises it.
func Parse(specs []ArgSpec, raw string) (Values, error) {
	for i, s := range specs {
		if s.ConsumeRest && i != len(specs)-1 {
			return nil, fmt.Errorf("commandengine/parser: consume_rest argument %q must be the last one declared", s.Name)
		}
	}

	out := make(Values, len(specs))
	words := strings.Fields(commands.NormalizeDecimalDigits(raw))
	consumed := make([]bool, len(words))

	for _, s := range specs {
		switch s.Type {
		case ArgDuration:
			found := false
			for i := 0; i < len(words); i++ {
				if consumed[i] {
					continue
				}
				tok := strings.ToLower(words[i])
				// "۳ ساعت" — a number immediately followed by a separate
				// unit word — checked BEFORE treating the bare number
				// alone as a (minutes) duration, so the more specific
				// two-token match always wins.
				if n, err := strconv.Atoi(tok); err == nil && n > 0 && i+1 < len(words) && !consumed[i+1] {
					if _, ok := enumwords.Resolve("duration_unit", strings.ToLower(words[i+1])); ok {
						out[s.Name] = words[i] + " " + words[i+1]
						consumed[i] = true
						consumed[i+1] = true
						found = true
						break
					}
				}
				if _, ok := looksLikeDuration(tok); ok {
					out[s.Name] = words[i]
					consumed[i] = true
					found = true
					break
				}
			}
			if !found && s.Required {
				return nil, fmt.Errorf("commandengine/parser: required duration argument %q not found in %q", s.Name, raw)
			}
		case ArgInteger:
			found := false
			for i := 0; i < len(words); i++ {
				if consumed[i] {
					continue
				}
				if _, err := strconv.Atoi(words[i]); err == nil {
					out[s.Name] = words[i]
					consumed[i] = true
					found = true
					break
				}
			}
			if !found && s.Required {
				return nil, fmt.Errorf("commandengine/parser: required integer argument %q not found in %q", s.Name, raw)
			}
		case ArgText:
			if s.ConsumeRest {
				var rest []string
				for i, w := range words {
					if !consumed[i] {
						rest = append(rest, w)
					}
				}
				val := strings.TrimSpace(strings.Join(rest, " "))
				if val != "" {
					out[s.Name] = val
				} else if s.Required {
					return nil, fmt.Errorf("commandengine/parser: required text argument %q not found in %q", s.Name, raw)
				}
			} else if s.Required {
				// A non-consume_rest text argument would need its own
				// token boundary rule — not needed by any Phase 0 command,
				// so it's an explicit unsupported error rather than silent
				// wrong behavior.
				return nil, fmt.Errorf("commandengine/parser: non-consume_rest text argument %q is not supported yet", s.Name)
			}
		default:
			return nil, fmt.Errorf("commandengine/parser: unknown argument type %q for %q", s.Type, s.Name)
		}
	}

	return out, nil
}

// DurationSeconds converts a raw duration token/pair Parse extracted
// (Values[name]) to seconds, using this package's own built-in
// conversion. Exposed for tests and for any future non-cmdhandler caller;
// the Phase 0 executor deliberately does NOT use this for the live ban
// action — see the package doc comment.
func DurationSeconds(raw string) int {
	fields := strings.Fields(strings.ToLower(commands.NormalizeDecimalDigits(raw)))
	compact := strings.Join(fields, "")
	if compact == "" {
		return 0
	}
	if seconds, ok := looksLikeDuration(compact); ok {
		return seconds
	}
	return 0
}
