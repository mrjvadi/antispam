package cmdhandler

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
)

func TestTimezoneForGroupLanguage(t *testing.T) {
	tests := map[locale.Lang]string{
		"fa":    "Asia/Tehran",
		"fa-IR": "Asia/Tehran",
		"tr":    "Europe/Istanbul",
		"ar":    "Asia/Riyadh",
		"ru":    "Europe/Moscow",
		"en":    "UTC",
		"xx":    "UTC",
	}
	for lang, want := range tests {
		if got := TimezoneForGroupLanguage(lang); got != want {
			t.Errorf("TimezoneForGroupLanguage(%q) = %q, want %q", lang, got, want)
		}
	}
}
