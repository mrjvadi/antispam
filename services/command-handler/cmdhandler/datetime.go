package cmdhandler

import (
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
)

// datetime.go renders timestamps the way a group's own members read them.
//
// Every user-facing date in this service used to be a hardcoded
// `t.Format("2006-01-02")` — a Gregorian date in Western digits in UTC,
// shown to Persian-speaking groups that read Jalali dates in Persian
// digits in Tehran time. shared/locale grew FormatDate/FormatTime
// (including real Gregorian→Jalali conversion) for exactly this, but
// nothing ever called them; found 2026-08-18 in a self-audit.
//
// The timezone comes from timezoneForGroupLanguage (nightmode.go), which
// already existed and already maps a group's language to a stable IANA
// zone — so a Persian group sees Tehran time without anyone having to
// configure anything.
//
// NOT for internal keys. Two other `Format("2006-01-02")` call sites in
// this service — the Redis message-rank day key (info.go) and the
// group-intelligence bucket key (groupintel.go) — are storage keys whose
// exact shape is a data-compatibility contract, not text anyone reads.
// Those must stay Gregorian/ASCII and are deliberately left alone.

// groupLocation resolves the time zone a group's dates should be shown
// in, falling back to UTC when the zone database has no entry (a
// stripped container image, most likely) rather than failing the render.
func groupLocation(lang locale.Lang) *time.Location {
	loc, err := time.LoadLocation(timezoneForGroupLanguage(lang))
	if err != nil {
		return time.UTC
	}
	return loc
}

// formatGroupDate renders a date alone — for things where the time of day
// carries no meaning (when a warning was issued, when a link was made).
func formatGroupDate(lang locale.Lang, t time.Time) string {
	return locale.FormatDate(lang, t, groupLocation(lang))
}

// formatGroupDateTime renders date and time together, for a moment whose
// hour actually matters (when a lottery closes, when a post goes out).
// No trailing "UTC" any more: the value is now in the group's own zone,
// so labelling it UTC would be actively wrong.
func formatGroupDateTime(lang locale.Lang, t time.Time) string {
	loc := groupLocation(lang)
	return locale.FormatDate(lang, t, loc) + " " + locale.FormatTime(lang, t, loc)
}
