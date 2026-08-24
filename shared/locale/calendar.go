// calendar.go implements real Gregorian → Jalali (Solar Hijri) date
// conversion — 2026-08-18, explicit user request ("تبدیل رو میخوام و
// جوری باشه که به همه‌ی زبان‌ها و تقویم‌های همه بیاد"). dateformat.go's
// own FormatDate previously rendered every date in the Gregorian
// calendar for every language, including fa — Iranian/Afghan users read
// dates in the Jalali calendar day-to-day, so a "correct" Persian date
// display needs actual calendar conversion, not just Persian month
// names glued onto a Gregorian date.
//
// The Calendar interface below is the "works for every language" half of
// the request: FormatDate never hardcodes which calendar a language
// uses — it asks calendarFor(lang), so a future language with its own
// calendar (e.g. an Islamic-Hijri-calendar locale) is a new Calendar
// implementation plus one line in calendarFor, not a FormatDate rewrite.
// Every language without a registered case falls back to Gregorian, the
// calendar the overwhelming majority of locales actually use.
//
// Month names come from shared/enumwords' gregorian_month/jalali_month
// catalogs (settings/enums.json), not a second, locale.T()-only word
// list — corrected 2026-08-18 after first landing them directly in
// settings/fa.json/en.json ("این‌ها رو باید مثل enums می‌ذاشتی چون داخل
// متن‌های ربات هم از این‌ها استفاده می‌کنیم"): a future feature that
// needs to *parse* a typed month name (e.g. a scheduled-post date) needs
// the exact same word list this display path renders, so both directions
// share the one catalog instead of risking two copies drifting apart.
package locale

import (
	"strconv"
	"time"

	"github.com/mrjvadi/antispamV2/shared/enumwords"
)

// Calendar converts a Gregorian instant into a different calendar
// system's (year, month, day) and names its months via the enumwords
// catalog named by MonthEnum.
type Calendar interface {
	ToDate(t time.Time) (year, month, day int)
	// MonthEnum names the enumwords enum (settings/enums.json) this
	// calendar's month numbers are registered under — "gregorian_month"
	// or "jalali_month".
	MonthEnum() string
}

type gregorianCalendar struct{}

func (gregorianCalendar) ToDate(t time.Time) (int, int, int) {
	return t.Year(), int(t.Month()), t.Day()
}

func (gregorianCalendar) MonthEnum() string { return "gregorian_month" }

type jalaliCalendar struct{}

func (jalaliCalendar) ToDate(t time.Time) (int, int, int) {
	return gregorianToJalali(t.Year(), int(t.Month()), t.Day())
}

func (jalaliCalendar) MonthEnum() string { return "jalali_month" }

// monthName renders month (1-12) in cal's calendar, in lang — via
// enumwords.DisplayWord, falling back to the bare number on a lookup
// miss (should only happen for a lang with no registered word, never for
// fa/en) rather than an empty string, so a display bug is visible, not
// silent.
func monthName(cal Calendar, lang Lang, month int) string {
	if word, ok := enumwords.DisplayWord(cal.MonthEnum(), string(lang), strconv.Itoa(month)); ok {
		return word
	}
	return strconv.Itoa(month)
}

// calendarFor maps a Lang to the calendar its readers actually use day to
// day. fa -> Jalali (Solar Hijri): both Iran and Afghanistan use it as
// their civil calendar. Every other/future language defaults to
// Gregorian.
func calendarFor(lang Lang) Calendar {
	switch lang {
	case Fa:
		return jalaliCalendar{}
	default:
		return gregorianCalendar{}
	}
}

// ── Gregorian <-> Jalali conversion ─────────────────────────────────────────
//
// Standard algorithmic (33-year intercalation cycle) Solar Hijri
// calendar via a Julian Day Number intermediate — the same well-known,
// widely-verified public algorithm (attributed to Ahmad Birashk) used by
// most software implementations of this calendar (as opposed to the true
// astronomical/observational calendar, which needs an ephemeris and is
// never what software means by "Jalali date"). Verified in
// calendar_test.go against real, independently-documented Nowruz dates
// (Persian New Year, 1 Farvardin) spanning decades, not just trusted by
// inspection.

// gregorianToJDN converts a proleptic Gregorian calendar date to a Julian
// Day Number — the calendar-agnostic integer day count every conversion
// here pivots through.
func gregorianToJDN(gy, gm, gd int) int {
	a := (14 - gm) / 12
	y := gy + 4800 - a
	m := gm + 12*a - 3
	return gd + (153*m+2)/5 + 365*y + y/4 - y/100 + y/400 - 32045
}

// jalaliToJDN is gregorianToJDN's Jalali-side counterpart — used only to
// locate a Jalali year's own 1 Farvardin, which jdnToJalali needs as its
// reference point.
func jalaliToJDN(jy, jm, jd int) int {
	var y int
	if jy >= 0 {
		y = jy - 474
	} else {
		y = jy - 473
	}
	cycleYear := y%2820 + 474
	var monthDays int
	if jm <= 7 {
		monthDays = (jm - 1) * 31
	} else {
		monthDays = (jm-1)*30 + 6
	}
	return jd + monthDays + (cycleYear*682-110)/2816 + (cycleYear-1)*365 + y/2820*1029983 + 1948320
}

// jdnToJalali converts a Julian Day Number to a Jalali calendar date.
func jdnToJalali(jdn int) (year, month, day int) {
	depoch := jdn - jalaliToJDN(475, 1, 1)
	cycle := depoch / 1029983
	cyear := depoch % 1029983

	ycycle := 2820
	if cyear != 1029982 {
		aux1 := cyear / 366
		aux2 := cyear % 366
		ycycle = (2134*aux1+2816*aux2+2815)/1028522 + aux1 + 1
	}

	year = ycycle + 2820*cycle + 474
	if year <= 0 {
		year--
	}

	yday := jdn - jalaliToJDN(year, 1, 1) + 1
	if yday <= 186 {
		month = (yday-1)/31 + 1
		day = (yday-1)%31 + 1
	} else {
		month = (yday-187)/30 + 7
		day = (yday-187)%30 + 1
	}
	return year, month, day
}

// gregorianToJalali converts a Gregorian calendar date to its Jalali
// equivalent.
func gregorianToJalali(gy, gm, gd int) (year, month, day int) {
	return jdnToJalali(gregorianToJDN(gy, gm, gd))
}
