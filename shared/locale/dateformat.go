// dateformat.go implements the date/time half of plan 013 §8.5: a stored
// instant (always UTC — storage never changes) is displayed in the
// group/user's own timezone, with locale-appropriate month names, digit
// set and field order.
//
// Gregorian calendar only, this pass. Many Persian-speaking users would
// expect Jalali (Solar Hijri) dates, but a correct Jalali conversion is a
// real algorithm (leap-year rule, epoch offset) that deserves its own
// dedicated, carefully-tested implementation rather than being bolted on
// here under this sub-step's scope — deliberately deferred as a follow-up,
// not silently skipped. In the meantime FormatDate renders Gregorian
// dates with Persian month-name transliterations (the convention already
// used when Persian text cites a Gregorian date), which is honest and
// correct for what it claims to do.
package locale

import (
	"fmt"
	"strconv"
	"time"
)

var faGregorianMonthNames = [12]string{
	"ژانویه", "فوریه", "مارس", "آوریل", "مه", "ژوئن",
	"ژوئیه", "اوت", "سپتامبر", "اکتبر", "نوامبر", "دسامبر",
}

var enMonthNames = [12]string{
	"January", "February", "March", "April", "May", "June",
	"July", "August", "September", "October", "November", "December",
}

// FormatDate renders t in loc's wall-clock time using lang's month names,
// digit set and field order. loc == nil is treated as UTC. Fa renders
// "day month year" (e.g. "۷ اوت ۲۰۲۶"); every other Lang renders English
// month-day-year order (e.g. "August 7, 2026") — the only two field
// orders either currently-shipped locale needs; a future locale may need
// its own case here rather than being forced into one of these two.
func FormatDate(lang Lang, t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	local := t.In(loc)
	day := ToLocaleDigits(lang, strconv.Itoa(local.Day()))
	year := ToLocaleDigits(lang, strconv.Itoa(local.Year()))
	switch lang {
	case Fa:
		return day + " " + faGregorianMonthNames[local.Month()-1] + " " + year
	default:
		return enMonthNames[local.Month()-1] + " " + day + ", " + year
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
