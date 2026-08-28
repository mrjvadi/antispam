package eventsmanager

import (
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
)

// datetime.go mirrors services/command-handler/cmdhandler/datetime.go's own
// doc comment: render timestamps the way a group's own members actually
// read them (Jalali calendar + Persian digits + Tehran time for a Persian
// group, plain Gregorian otherwise) rather than a bare UTC/Gregorian
// t.Format. Built 2026-08-27 for the welcome message's "ساعت"/"تاریخ"
// lines — the only place in this service that renders a date/time to a
// group member so far. Kept as this service's own small wrapper (rather
// than importing cmdhandler, a separate Go module) around the shared
// locale.FormatDate/FormatTime/FormatWeekday/TimezoneForLanguage helpers,
// same "each service owns a thin copy of this glue" precedent.

// groupLocation resolves the time zone a group's dates should be shown in,
// falling back to UTC when the zone database has no entry.
func groupLocation(lang locale.Lang) *time.Location {
	loc, err := time.LoadLocation(locale.TimezoneForLanguage(lang))
	if err != nil {
		return time.UTC
	}
	return loc
}

// formatGroupWeekdayDate renders a weekday name alongside the date
// ("پنجشنبه ۰۵ شهریور ۱۴۰۵") — the shape a person greeting someone would
// actually say, not a bare date.
func formatGroupWeekdayDate(lang locale.Lang, t time.Time) string {
	loc := groupLocation(lang)
	return locale.FormatWeekday(lang, t, loc) + " " + locale.FormatDate(lang, t, loc)
}

// formatGroupTime renders t's wall-clock hour:minute in the group's zone.
func formatGroupTime(lang locale.Lang, t time.Time) string {
	return locale.FormatTime(lang, t, groupLocation(lang))
}
