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
		wantInvalid      bool
	}{
		{"limit only", "۵", 5, "", 0, false},
		{"mode only, no duration", "سکوت", 0, "mute", 0, false},
		{"limit and mode, no duration", "۵ سکوت", 5, "mute", 0, false},
		{"limit, mode, and hour duration — the exact live repro", "۵ سکوت ۲ ساعت", 5, "mute", 2 * 3600, false},
		{"limit, mode, and week duration", "۵ سکوت ۲ هفته", 5, "mute", 2 * 604800, false},
		{"limit, mode, and year duration", "۵ سکوت ۹۰ سال", 5, "mute", 90 * 31536000, false},
		{"mode and duration, no limit", "سکوت ۳۰ دقیقه", 0, "mute", 30 * 60, false},
		{"kick mode, no duration meaningful for it but still parsed if given", "۱۰ اخراج", 10, "kick", 0, false},
		{"empty", "", 0, "", 0, false},
		{"garbage", "قهوه", 0, "", 0, false},
		// Found live 2026-09-06: an explicit zero/negative duration used
		// to silently fall back to "leave unchanged" (durationSecs' own
		// zero-means-unchanged convention), reporting success with no
		// hint the number did nothing — same bug class as /mute's.
		{"limit, mode, and explicit zero duration — must be rejected, not silently ignored", "۵ سکوت ۰", 5, "mute", 0, true},
		{"mode and explicit negative duration — must be rejected", "سکوت -۵", 0, "mute", 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			limit, mode, duration, invalid := parseWarnSettingsArgs(c.args)
			if limit != c.wantLimit || mode != c.wantMode || duration != c.wantDurationSecs || invalid != c.wantInvalid {
				t.Errorf("parseWarnSettingsArgs(%q) = (%d, %q, %d, %v), want (%d, %q, %d, %v)",
					c.args, limit, mode, duration, invalid, c.wantLimit, c.wantMode, c.wantDurationSecs, c.wantInvalid)
			}
		})
	}
}
