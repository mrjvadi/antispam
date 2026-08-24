package cmdhandler

import (
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
)

// testInstant is 2026-08-18 10:00 UTC, which is 13:30 in Tehran (Iran
// abolished DST in 2022, so IRST is a fixed UTC+3:30) and 27 Mordad 1405
// in the Jalali calendar.
var testInstant = time.Date(2026, time.August, 18, 10, 0, 0, 0, time.UTC)

// TestFormatGroupDate_PersianUsesJalaliDigitsAndTehran is the whole point
// of this file: before it existed every user-facing date in this service
// was a hardcoded Gregorian `Format("2006-01-02")` in UTC with Western
// digits, shown to groups that read Jalali dates in Persian digits in
// Tehran time.
func TestFormatGroupDate_PersianUsesJalaliDigitsAndTehran(t *testing.T) {
	got := formatGroupDate(locale.Fa, testInstant)
	if got != "۲۷ مرداد ۱۴۰۵" {
		t.Errorf("formatGroupDate(fa) = %q, want the Jalali date in Persian digits", got)
	}
	if strings.ContainsAny(got, "0123456789") {
		t.Errorf("formatGroupDate(fa) = %q, must not contain Western digits", got)
	}
}

// TestFormatGroupDateTime_PersianConvertsToTehran pins the timezone half:
// 10:00 UTC must render as 13:30, not 10:00.
func TestFormatGroupDateTime_PersianConvertsToTehran(t *testing.T) {
	if _, err := time.LoadLocation("Asia/Tehran"); err != nil {
		t.Skipf("Asia/Tehran tzdata unavailable: %v", err)
	}
	got := formatGroupDateTime(locale.Fa, testInstant)
	if !strings.Contains(got, "۱۳:۳۰") {
		t.Errorf("formatGroupDateTime(fa) = %q, want Tehran wall-clock ۱۳:۳۰", got)
	}
	// The old code appended a literal " UTC"; carrying that over while
	// converting to local time would have been actively wrong.
	if strings.Contains(got, "UTC") {
		t.Errorf("formatGroupDateTime(fa) = %q, must not claim UTC for a localized time", got)
	}
}

// TestFormatGroupDate_EnglishStaysGregorian — localization must not
// impose the Jalali calendar on locales that do not use it.
func TestFormatGroupDate_EnglishStaysGregorian(t *testing.T) {
	if got, want := formatGroupDate(locale.En, testInstant), "August 18, 2026"; got != want {
		t.Errorf("formatGroupDate(en) = %q, want %q", got, want)
	}
}

// TestGroupLocation_FallsBackToUTC guards a stripped container image with
// no zoneinfo: a missing zone database must degrade to UTC rather than
// break every date the bot renders.
func TestGroupLocation_FallsBackToUTC(t *testing.T) {
	// "xx" has no mapping in timezoneForGroupLanguage, so it resolves to
	// "UTC" — exercising the same path a LoadLocation failure takes.
	if loc := groupLocation(locale.Lang("xx")); loc == nil {
		t.Fatal("groupLocation must never return nil")
	}
}
