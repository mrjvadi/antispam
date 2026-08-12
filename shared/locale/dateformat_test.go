package locale

import (
	"testing"
	"time"
)

func TestFormatDate(t *testing.T) {
	tehran, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		t.Skipf("Asia/Tehran tzdata unavailable in this environment: %v", err)
	}
	// 2026-08-07T10:00:00Z is 2026-08-07 13:30 in Asia/Tehran (Iran
	// abolished DST in 2022; IRST is a fixed UTC+3:30 year-round now).
	instant := time.Date(2026, time.August, 7, 10, 0, 0, 0, time.UTC)

	if got, want := FormatDate(En, instant, tehran), "August 7, 2026"; got != want {
		t.Errorf("FormatDate(En) = %q, want %q", got, want)
	}
	if got, want := FormatDate(Fa, instant, tehran), "۷ اوت ۲۰۲۶"; got != want {
		t.Errorf("FormatDate(Fa) = %q, want %q", got, want)
	}
}

func TestFormatDate_NilLocationTreatedAsUTC(t *testing.T) {
	instant := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	if got, want := FormatDate(En, instant, nil), "January 1, 2026"; got != want {
		t.Errorf("FormatDate(nil loc) = %q, want %q", got, want)
	}
}

func TestFormatTime(t *testing.T) {
	tehran, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		t.Skipf("Asia/Tehran tzdata unavailable in this environment: %v", err)
	}
	// 10:05 UTC + 3:30 (fixed IRST) = 13:35 Tehran.
	instant := time.Date(2026, time.August, 7, 10, 5, 0, 0, time.UTC)

	if got, want := FormatTime(En, instant, tehran), "13:35"; got != want {
		t.Errorf("FormatTime(En) = %q, want %q", got, want)
	}
	if got, want := FormatTime(Fa, instant, tehran), "۱۳:۳۵"; got != want {
		t.Errorf("FormatTime(Fa) = %q, want %q", got, want)
	}
}
