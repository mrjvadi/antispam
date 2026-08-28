package cmdhandler

import "testing"

// TestParseWarnSettingsArgs pins the exact live bug found 2026-08-28:
// "تنظیم اخطار ۵ سکوت ۲ ساعت" silently ignored both the mode and the
// duration because splitLockMode only recognizes a mode word as the very
// last field, and "ساعت" (the duration's unit) was always the real last
// field whenever a duration was given.
func TestParseWarnSettingsArgs(t *testing.T) {
	cases := []struct {
		name             string
		args             string
		wantLimit        int
		wantMode         string
		wantDurationSecs int
	}{
		{"limit only", "۵", 5, "", 0},
		{"mode only, no duration", "سکوت", 0, "mute", 0},
		{"limit and mode, no duration", "۵ سکوت", 5, "mute", 0},
		{"limit, mode, and hour duration — the exact live repro", "۵ سکوت ۲ ساعت", 5, "mute", 2 * 3600},
		{"limit, mode, and week duration", "۵ سکوت ۲ هفته", 5, "mute", 2 * 604800},
		{"limit, mode, and year duration", "۵ سکوت ۹۰ سال", 5, "mute", 90 * 31536000},
		{"mode and duration, no limit", "سکوت ۳۰ دقیقه", 0, "mute", 30 * 60},
		{"kick mode, no duration meaningful for it but still parsed if given", "۱۰ اخراج", 10, "kick", 0},
		{"empty", "", 0, "", 0},
		{"garbage", "قهوه", 0, "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			limit, mode, duration := parseWarnSettingsArgs(c.args)
			if limit != c.wantLimit || mode != c.wantMode || duration != c.wantDurationSecs {
				t.Errorf("parseWarnSettingsArgs(%q) = (%d, %q, %d), want (%d, %q, %d)",
					c.args, limit, mode, duration, c.wantLimit, c.wantMode, c.wantDurationSecs)
			}
		})
	}
}
