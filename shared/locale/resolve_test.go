package locale

import "testing"

// resolve_test.go covers plan 045 (Plan 013 Phase C, sub-step 2): the BCP
// 47 normalizer and §8.1's two independent resolve chains.

func TestNormalizeBCP47(t *testing.T) {
	cases := []struct {
		raw      string
		wantLang Lang
		wantOK   bool
	}{
		{"fa", Fa, true},
		{"en", En, true},
		{"EN", En, true},
		{"en-US", En, true},  // falls back to primary subtag "en"
		{"fa-IR", Fa, true},  // falls back to primary subtag "fa"
		{"en_US", En, true},  // underscore separator
		{"  fa  ", Fa, true}, // whitespace trimmed
		{"", "", false},      // empty
		{"xx-YY", "", false}, // genuinely unknown
		{"xx", "", false},    // genuinely unknown, no prefix to fall back to
	}
	for _, c := range cases {
		t.Run(c.raw, func(t *testing.T) {
			lang, ok := NormalizeBCP47(c.raw)
			if ok != c.wantOK {
				t.Fatalf("NormalizeBCP47(%q) ok = %v, want %v", c.raw, ok, c.wantOK)
			}
			if ok && lang != c.wantLang {
				t.Errorf("NormalizeBCP47(%q) = %q, want %q", c.raw, lang, c.wantLang)
			}
		})
	}
}

func TestIsKnownLang(t *testing.T) {
	if !IsKnownLang(Fa) {
		t.Error("Fa should be a known/loaded catalog")
	}
	if !IsKnownLang(En) {
		t.Error("En should be a known/loaded catalog")
	}
	if IsKnownLang(Lang("xx")) {
		t.Error("xx should not be a known catalog")
	}
}

func TestResolveUserUILocale_ExplicitPreferenceWins(t *testing.T) {
	got := ResolveUserUILocale("fa", "en", "en")
	if got != Fa {
		t.Errorf("got %q, want fa (explicit preference beats current/last)", got)
	}
}

func TestResolveUserUILocale_FallsBackToCurrentLanguageCode(t *testing.T) {
	got := ResolveUserUILocale("", "fa-IR", "en")
	if got != Fa {
		t.Errorf("got %q, want fa (from current language_code)", got)
	}
}

func TestResolveUserUILocale_FallsBackToLastKnown_OnlyWhenCurrentOmitted(t *testing.T) {
	got := ResolveUserUILocale("", "", "fa")
	if got != Fa {
		t.Errorf("got %q, want fa (from last known, since current was omitted)", got)
	}
}

func TestResolveUserUILocale_CurrentPresentButUnknownDoesNotFallThroughToLastKnown(t *testing.T) {
	// "current language_code omits it" means empty, not "present but
	// unrecognized" — an unrecognized current code still takes precedence
	// over falling back to a stale last-known value, matching §8.1's own
	// "فقط وقتی current آن را حذف کرده" (only when the current update
	// omits it) wording literally.
	got := ResolveUserUILocale("", "xx-YY", "fa")
	if got != En {
		t.Errorf("got %q, want en (unrecognized current code falls to English, not last-known fa)", got)
	}
}

func TestResolveUserUILocale_UltimateFallbackIsEnglish(t *testing.T) {
	got := ResolveUserUILocale("", "", "")
	if got != En {
		t.Errorf("got %q, want en", got)
	}
}

func TestResolveGroupOutputLocale_ExplicitSettingWins(t *testing.T) {
	got := ResolveGroupOutputLocale("en")
	if got != En {
		t.Errorf("got %q, want en", got)
	}
}

func TestResolveGroupOutputLocale_DefaultsToInstallationDefault(t *testing.T) {
	got := ResolveGroupOutputLocale("")
	if got != DefaultLang {
		t.Errorf("got %q, want DefaultLang (%q)", got, DefaultLang)
	}
}

func TestResolveGroupOutputLocale_UnrecognizedSettingFallsToInstallationDefault(t *testing.T) {
	got := ResolveGroupOutputLocale("xx-YY")
	if got != DefaultLang {
		t.Errorf("got %q, want DefaultLang (%q)", got, DefaultLang)
	}
}
