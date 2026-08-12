package msganalyzer

import (
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

// isExempt and matchFilter used to each cost their own Mongo query (plus,
// briefly, their own separate Redis caches) on every single text message.
// At the user's request ("همشون رو داخل یه چیزی می‌ذاریم... با یه
// ریکوئست کل اطلاعات یه گروه رو می‌تونیم بگیریم"), exemptions and
// filters now live inside the same per-group settings document/snapshot
// every call site here already fetches once (handle()'s `settings :=
// a.resolveSettings(...)`, AnalyzeWithSettings' own settings parameter) —
// so both are now pure, zero-I/O map lookups on a value the caller
// already has in hand. No ctx, no *Analyzer receiver, no store of any
// kind needed anymore.

// isExempt reports whether userID is exempt from message-analyzer's
// automated Rule Engine actions in this group (Rose's Approvals /
// DigiAnti's معاف — phase 3G).
func isExempt(settings groupsettings.Settings, userID int64) bool {
	_, ok := settings.Exemptions[strconv.FormatInt(userID, 10)]
	return ok
}

// matchFilter checks text against every filter trigger configured for a
// group (phase 3I — Rose §6.1 / DigiAnti's کلمات فیلتر), returning the
// first match's reply content. Matching is a plain case-insensitive
// substring check — Rose's prefix/exact/wildcard/lookalike modes are a
// follow-up, not this pass.
func matchFilter(settings groupsettings.Settings, text string) (content string, found bool) {
	if text == "" {
		return "", false
	}
	lower := strings.ToLower(text)
	for trigger, entry := range settings.Filters {
		if strings.Contains(lower, trigger) {
			return entry.Content, true
		}
	}
	return "", false
}
