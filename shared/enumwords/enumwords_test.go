package enumwords

import (
	"strconv"
	"testing"
)

func TestResolve_KnownWords(t *testing.T) {
	tests := []struct {
		enum, word, want string
	}{
		{"bool_toggle", "on", "on"},
		{"bool_toggle", "روشن", "on"},
		{"bool_toggle", "فعال", "on"},
		{"bool_toggle", "OFF", "off"}, // case-insensitive
		{"duration_unit", "s", "second"},
		{"duration_unit", "ثانیه", "second"},
		{"duration_unit", "h", "hour"},
		{"gregorian_month", "January", "1"},
		{"gregorian_month", "jan", "1"},
		{"gregorian_month", "ژانویه", "1"},
		{"jalali_month", "مرداد", "5"},
		{"jalali_month", "Mordad", "5"},
		// 2026-08-18 review findings: "سکوت" is this codebase's own
		// established word for muting a person everywhere else (see
		// cmd.mod_mute_done etc. in settings/fa.json) — "خاموش‌کردن"
		// ("turning off") alone was inconsistent and less intuitive to
		// type. "multi choice"/"multichoice" are natural-language
		// variants of the internal value string "multi_choice", which is
		// unnatural for a person to actually type.
		{"emergency_join_policy", "سکوت", "mute"},
		{"emergency_join_policy", "خاموش‌کردن", "mute"},
		{"captcha_type", "multi choice", "multi_choice"},
		{"captcha_type", "multichoice", "multi_choice"},
	}
	for _, tt := range tests {
		got, ok := Resolve(tt.enum, tt.word)
		if !ok || got != tt.want {
			t.Errorf("Resolve(%q, %q) = (%q, %v), want (%q, true)", tt.enum, tt.word, got, ok, tt.want)
		}
	}
}

func TestResolve_UnknownWordOrEnum(t *testing.T) {
	if _, ok := Resolve("bool_toggle", "banana"); ok {
		t.Error("expected unrecognized word to miss")
	}
	if _, ok := Resolve("no_such_enum", "on"); ok {
		t.Error("expected unrecognized enum to miss")
	}
}

// TestDisplayWord_PreservesCase guards a real bug found 2026-08-18: the
// English gregorian_month/jalali_month catalog entries were first written
// all-lowercase ("january", "farvardin", ...) since only Resolve
// (case-insensitive parsing) was in mind — DisplayWord returns a catalog
// word verbatim, so FormatDate silently rendered "august 7, 2026" instead
// of "August 7, 2026" until the catalog words themselves were properly
// capitalized. This pins that the primary (first) word for each
// gregorian_month/jalali_month entry is display-ready, not just
// parse-ready.
func TestDisplayWord_PreservesCase(t *testing.T) {
	if got, ok := DisplayWord("gregorian_month", "en", "8"); !ok || got != "August" {
		t.Errorf("DisplayWord(gregorian_month, en, 8) = (%q, %v), want (\"August\", true)", got, ok)
	}
	if got, ok := DisplayWord("jalali_month", "en", "5"); !ok || got != "Mordad" {
		t.Errorf("DisplayWord(jalali_month, en, 5) = (%q, %v), want (\"Mordad\", true)", got, ok)
	}
	if got, ok := DisplayWord("jalali_month", "fa", "5"); !ok || got != "مرداد" {
		t.Errorf("DisplayWord(jalali_month, fa, 5) = (%q, %v), want (\"مرداد\", true)", got, ok)
	}
}

func TestDisplayWord_UnknownMisses(t *testing.T) {
	if _, ok := DisplayWord("gregorian_month", "en", "13"); ok {
		t.Error("expected out-of-range month value to miss")
	}
	if _, ok := DisplayWord("gregorian_month", "de", "1"); ok {
		t.Error("expected unregistered language to miss")
	}
	if _, ok := DisplayWord("no_such_enum", "en", "1"); ok {
		t.Error("expected unrecognized enum to miss")
	}
}

// TestResolveAndDisplayWord_RoundTrip proves the two directions stay in
// sync with each other by construction (same catalog) — every enum
// value's primary display word must itself resolve back to that same
// value.
func TestResolveAndDisplayWord_RoundTrip(t *testing.T) {
	for _, enum := range []string{"gregorian_month", "jalali_month"} {
		for i := 1; i <= 12; i++ {
			value := strconv.Itoa(i)
			for _, lang := range []string{"en", "fa"} {
				word, ok := DisplayWord(enum, lang, value)
				if !ok {
					t.Fatalf("DisplayWord(%q, %q, %q) missing", enum, lang, value)
				}
				resolved, ok := Resolve(enum, word)
				if !ok || resolved != value {
					t.Errorf("Resolve(%q, %q) = (%q, %v), want (%q, true) — round-trip from DisplayWord(%q,%q,%q)",
						enum, word, resolved, ok, value, enum, lang, value)
				}
			}
		}
	}
}
