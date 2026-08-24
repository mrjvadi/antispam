package cmdhandler

import "testing"

// TestSplitCommandArgs_DurationFirst is the live bug, 2026-08-21: an admin
// typed «سکوت ۳ ساعت @MrAlfaIr» and the bot muted user id 3.
func TestSplitCommandArgs_DurationFirst(t *testing.T) {
	got := splitCommandArgs("۳ ساعت @MrAlfaIr")
	if got.Target != "@MrAlfaIr" {
		t.Errorf("Target = %q, want %q — reading the leading number as the target "+
			"is what muted user id 3 instead of the named user", got.Target, "@MrAlfaIr")
	}
	if got.Duration != "3 ساعت" {
		t.Errorf("Duration = %q, want %q", got.Duration, "3 ساعت")
	}
	if secs := parseDuration("۳ ساعت @MrAlfaIr"); secs != 3*3600 {
		t.Errorf("parseDuration = %d seconds, want %d (3 hours)", secs, 3*3600)
	}
}

// TestSplitCommandArgs_TargetFirstStillWorks — the original order must not
// regress; it is the one the whole command set was built around.
func TestSplitCommandArgs_TargetFirstStillWorks(t *testing.T) {
	cases := []struct {
		in       string
		target   string
		duration int
	}{
		{"@MrAlfaIr ۳ ساعت", "@MrAlfaIr", 3 * 3600},
		{"@MrAlfaIr 2h", "@MrAlfaIr", 2 * 3600},
		{"@MrAlfaIr 5", "@MrAlfaIr", 5 * 60}, // bare number = minutes
		{"7654321 5", "7654321", 5 * 60},     // raw id + minutes
		// A lone raw id has no duration to find, so parseDuration falls back
		// to reading it as a bare number (= minutes). Pre-existing behavior,
		// unchanged by this fix and pinned here so it is visible: the value
		// is far past ValidateDuration's ceiling, so «سکوت 7654321» with no
		// reply is rejected downstream and silently does nothing. Separate
		// bug from the one this file fixes.
		{"7654321", "7654321", 7654321 * 60},
		{"@MrAlfaIr", "@MrAlfaIr", 0},           // username alone
		{"۳ ساعت 7654321", "7654321", 3 * 3600}, // duration first, raw id last
	}
	for _, c := range cases {
		got := splitCommandArgs(c.in)
		if got.Target != c.target {
			t.Errorf("splitCommandArgs(%q).Target = %q, want %q", c.in, got.Target, c.target)
		}
		if secs := parseDuration(c.in); secs != c.duration {
			t.Errorf("parseDuration(%q) = %d, want %d", c.in, secs, c.duration)
		}
	}
}

// TestSplitCommandArgs_ReplyOnlyDuration covers the reply-based path, where
// there is no target token at all and every token is duration.
func TestSplitCommandArgs_ReplyOnlyDuration(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int
	}{
		{"۳ ساعت", 3 * 3600},
		{"2h", 2 * 3600},
		{"30 دقیقه", 30 * 60},
		{"5", 5 * 60},
		{"", 0},
	} {
		if got := parseDuration(c.in); got != c.want {
			t.Errorf("parseDuration(%q) = %d, want %d", c.in, got, c.want)
		}
	}
	// A lone bare number in a reply is minutes, not a user id — but
	// splitCommandArgs still reports it as a Target candidate, because with
	// no reply it genuinely is one. resolveTarget returns early on a reply,
	// so the two never conflict; this pins that parseDuration is the one
	// that decides in the reply case.
	if got := splitCommandArgs("5"); got.Target != "5" {
		t.Errorf("Target = %q, want %q — a bare number with no reply is a user id", got.Target, "5")
	}
}

// TestSplitCommandArgs_UnitWordIsNeverATarget is the core invariant: no
// number that belongs to a duration may ever be mistaken for a user.
func TestSplitCommandArgs_UnitWordIsNeverATarget(t *testing.T) {
	for _, in := range []string{
		"۳ ساعت", "3 hour", "30 دقیقه", "2 روز", "10 ثانیه", "1 هفته", "3h", "5دقیقه",
	} {
		if got := splitCommandArgs(in); got.Target != "" {
			t.Errorf("splitCommandArgs(%q).Target = %q, want empty — this is a duration, "+
				"and treating its number as a user id moderates a random account", in, got.Target)
		}
	}
}
