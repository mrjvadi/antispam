package cmdhandler

import (
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/enumwords"
)

// commandargs.go splits a moderation command's arguments into "who" and
// "how long", in any order.
//
// Live bug, 2026-08-21: an admin typed «سکوت ۳ ساعت @MrAlfaIr» and the bot
// replied «کاربر 3 سکوت شد» — it muted user id 3. Both parsers independently
// assumed the target comes first: resolveTarget took Fields(args)[0], and
// parseDuration skipped a leading field it guessed was the target. So the
// leading «۳» was read as a user id, and the real target (@MrAlfaIr, at the
// end) was never looked at.
//
// Duration-first is a natural Persian word order — "mute for three hours,
// @user" — and the reference bot accepts it, so this is a parsing gap, not
// operator error. Both readings are now produced by this one function
// instead of two that have to agree by coincidence.
//
// The classification rule is positional-independent and deterministic:
//   - a token starting with "@" is the target, wherever it appears;
//   - a number immediately followed by a duration unit ("۳ ساعت"), or a
//     compact number+unit ("3h"), is duration — never a target;
//   - any other bare number is a candidate target (raw user ids are posted
//     and acted on all the time — see resolveTarget's reply-to-id path).
type commandArgs struct {
	// Target is the @username (with "@") or bare user id token, empty when
	// the command relies on a reply instead.
	Target string
	// Duration is the remaining tokens, joined — fed to parseDuration.
	Duration string
}

// splitCommandArgs classifies each token of a moderation command's argument
// string. It never returns an error: an unrecognized token simply falls
// through to Duration, where parseDuration already treats anything it can't
// read as "no duration given".
func splitCommandArgs(args string) commandArgs {
	fields := strings.Fields(commands.NormalizeDecimalDigits(strings.TrimSpace(args)))
	var out commandArgs
	var rest []string

	for i := 0; i < len(fields); i++ {
		f := fields[i]

		if strings.HasPrefix(f, "@") {
			if out.Target == "" {
				out.Target = f
			}
			continue
		}

		// "۳ ساعت" — a number whose next token is a unit word. Consume both
		// so the number can never be mistaken for a user id.
		if isPositiveInteger(f) && i+1 < len(fields) {
			if _, ok := enumwords.Resolve("duration_unit", strings.ToLower(fields[i+1])); ok {
				rest = append(rest, f, fields[i+1])
				i++
				continue
			}
		}

		// "3h" / "5دقیقه" — number and unit already fused in one token.
		if m := durationSuffixRE.FindStringSubmatch(strings.ToLower(f)); len(m) == 3 {
			if _, ok := enumwords.Resolve("duration_unit", m[2]); ok {
				rest = append(rest, f)
				continue
			}
		}

		// A bare number with no unit after it. The first one is the target;
		// a second (e.g. "سکوت 7654321 5" = mute that id for 5 minutes) is
		// duration, matching parseDuration's bare-number-means-minutes rule.
		if isPositiveInteger(f) && out.Target == "" {
			out.Target = f
			continue
		}

		rest = append(rest, f)
	}

	out.Duration = strings.Join(rest, " ")
	return out
}
