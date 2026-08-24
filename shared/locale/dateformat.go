// dateformat.go implements the date/time half of plan 013 §8.5: a stored
// instant (always UTC — storage never changes) is displayed in the
// group/user's own timezone, in the calendar/month names/digit set/field
// order its language's readers actually use — see calendar.go's own
// Calendar interface (fa -> real Jalali/Solar Hijri conversion, added
// 2026-08-18 at explicit user request; every other language -> Gregorian).
package locale

import (
	"fmt"
	"strconv"
	"time"
)

// FormatDate renders t in loc's wall-clock time using lang's calendar
// (calendarFor), month names, digit set and field order. loc == nil is
// treated as UTC. Fa renders "day month year" in the Jalali calendar
// (e.g. "۱۶ مرداد ۱۴۰۵"); every other Lang renders Gregorian
// month-day-year order (e.g. "August 7, 2026") — the only two field
// orders either currently-shipped locale needs; a future locale may need
// its own case here rather than being forced into one of these two.
func FormatDate(lang Lang, t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	local := t.In(loc)
	cal := calendarFor(lang)
	y, m, d := cal.ToDate(local)
	day := ToLocaleDigits(lang, strconv.Itoa(d))
	year := ToLocaleDigits(lang, strconv.Itoa(y))
	month := monthName(cal, lang, m)
	switch lang {
	case Fa:
		return day + " " + month + " " + year
	default:
		return month + " " + day + ", " + year
	}
}

// FormatTime renders t's wall-clock hour:minute in loc, using lang's digit
// set. 24-hour clock for every currently-shipped locale — neither fa nor
// en's Telegram-facing copy in this project uses a 12-hour/AM-PM
// convention, so that distinction isn't built until a locale that needs
// it actually ships.
func FormatTime(lang Lang, t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	local := t.In(loc)
	return ToLocaleDigits(lang, fmt.Sprintf("%02d:%02d", local.Hour(), local.Minute()))
}
