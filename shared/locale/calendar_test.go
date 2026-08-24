package locale

import "testing"

// TestGregorianToJalali_NowruzDates pins gregorianToJalali against real,
// independently-documented Nowruz (Persian New Year, 1 Farvardin) dates
// spanning three decades — the standard way to sanity-check a Jalali
// calendar implementation, since Nowruz's Gregorian date is public,
// widely recorded, and moves between March 20/21 depending on the
// Jalali leap-year pattern (catching an off-by-one in the 33-year
// intercalation cycle immediately). Every case here must land on Jalali
// month 1, day 1.
func TestGregorianToJalali_NowruzDates(t *testing.T) {
	cases := []struct {
		gy, gm, gd int
		wantJY     int
	}{
		{1996, 3, 20, 1375},
		{2000, 3, 20, 1379},
		{2013, 3, 21, 1392},
		{2015, 3, 21, 1394},
		{2017, 3, 21, 1396},
		{2019, 3, 21, 1398},
		{2020, 3, 20, 1399},
		{2021, 3, 21, 1400},
		{2022, 3, 21, 1401},
		{2023, 3, 21, 1402},
		{2024, 3, 20, 1403},
		{2025, 3, 20, 1404},
		{2026, 3, 21, 1405},
	}
	for _, c := range cases {
		jy, jm, jd := gregorianToJalali(c.gy, c.gm, c.gd)
		if jy != c.wantJY || jm != 1 || jd != 1 {
			t.Errorf("gregorianToJalali(%d,%d,%d) = %d-%d-%d, want %d-1-1",
				c.gy, c.gm, c.gd, jy, jm, jd, c.wantJY)
		}
	}
}

// TestGregorianToJalali_MidYear pins a non-Nowruz date, so a bug that
// only shows up once yday crosses into the second half of the Jalali
// year (months 7-12 are 30 days, not 31 — see jdnToJalali's own
// yday <= 186 split) can't hide behind the Nowruz-only coverage above.
func TestGregorianToJalali_MidYear(t *testing.T) {
	jy, jm, jd := gregorianToJalali(2026, 8, 7)
	if jy != 1405 || jm != 5 || jd != 16 {
		t.Errorf("gregorianToJalali(2026,8,7) = %d-%d-%d, want 1405-5-16", jy, jm, jd)
	}
}
