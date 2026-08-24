package cmdhandler

import (
	"strings"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// censor.go masks profanity when a stored violation is shown back to a
// group (2026-08-22 user request: "اگه فحش بود بیا شطرنجی نمایش بده").
//
// Deliberately a *display* concern, not a storage one. The audit log and
// the warns table keep the word that was actually used — an admin
// reviewing a contested warning, or anyone auditing a moderation decision
// later, needs to see what really happened. What should not happen is the
// bot reprinting the slur into the same group it just removed it from,
// which is what «اخطارها» was doing: the lock deletes the message, and
// then the warnings list quotes it back verbatim to everyone who asks.

// censorMask is the character stood in for each hidden rune.
const censorMask = '*'

// maskWord hides a word while leaving it recognisable to someone who
// already knows which incident is being discussed — first and last rune
// kept, middle replaced. A word of one or two runes is masked completely,
// since keeping both ends of a two-letter word hides nothing.
func maskWord(w string) string {
	runes := []rune(w)
	if len(runes) == 0 {
		return w
	}
	if len(runes) <= 2 {
		return strings.Repeat(string(censorMask), len(runes))
	}
	out := make([]rune, len(runes))
	out[0] = runes[0]
	out[len(runes)-1] = runes[len(runes)-1]
	for i := 1; i < len(runes)-1; i++ {
		out[i] = censorMask
	}
	return string(out)
}

// censorDetail masks a violation's detail when the violation is profanity.
// Every other violation type is returned untouched: a blocked domain or a
// flood count is not offensive, and hiding it would make the list useless.
func censorDetail(violationType, detail string) string {
	if !strings.EqualFold(violationType, string(models.ViolationProfanity)) {
		return detail
	}
	// ProfanityRule joins the words it matched with commas.
	parts := strings.Split(detail, ",")
	for i, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		// Replace in place so any surrounding spacing survives.
		parts[i] = strings.Replace(p, trimmed, maskWord(trimmed), 1)
	}
	return strings.Join(parts, ",")
}

// censorReason masks a stored reason string of the form
// "<violation type>: <detail>" — the shape action-worker writes into the
// warns table and the audit log.
//
// A reason with no ":" separator is returned unchanged rather than guessed
// at: an admin's own free-text warn reason is not a violation detail and
// must not be mangled.
func censorReason(reason string) string {
	violationType, detail, found := strings.Cut(reason, ":")
	if !found {
		return reason
	}
	masked := censorDetail(strings.TrimSpace(violationType), detail)
	if masked == detail {
		return reason
	}
	return violationType + ":" + masked
}
