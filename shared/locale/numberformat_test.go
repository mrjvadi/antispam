package locale

import "testing"

func TestToLocaleDigits(t *testing.T) {
	cases := []struct {
		lang Lang
		in   string
		want string
	}{
		{Fa, "0123456789", "۰۱۲۳۴۵۶۷۸۹"},
		{Fa, "-42", "-۴۲"},
		{En, "0123456789", "0123456789"},
		{En, "-42", "-42"},
		{Lang("xx"), "42", "42"}, // unshipped locale passes through unchanged
	}
	for _, c := range cases {
		if got := ToLocaleDigits(c.lang, c.in); got != c.want {
			t.Errorf("ToLocaleDigits(%q, %q) = %q, want %q", c.lang, c.in, got, c.want)
		}
	}
}

func TestFormatPercent(t *testing.T) {
	cases := []struct {
		lang  Lang
		ratio float64
		want  string
	}{
		{En, 0.7, "70%"},
		{En, 1.0, "100%"},
		{En, 0.0, "0%"},
		{Fa, 0.7, "٪۷۰"},
		{Fa, 0.705, "٪۷۱"}, // rounds to nearest whole percent
	}
	for _, c := range cases {
		if got := FormatPercent(c.lang, c.ratio); got != c.want {
			t.Errorf("FormatPercent(%q, %v) = %q, want %q", c.lang, c.ratio, got, c.want)
		}
	}
}
