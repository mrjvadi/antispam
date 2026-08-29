package msganalyzer

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

func TestIsExempt(t *testing.T) {
	settings := groupsettings.Settings{
		Exemptions: map[string]groupsettings.ExemptionEntry{
			"111": {AddedBy: 999, Reason: "trusted"},
		},
	}
	if !isExempt(settings, 111) {
		t.Error("111 should be exempt")
	}
	if isExempt(settings, 222) {
		t.Error("222 should not be exempt")
	}
	if isExempt(groupsettings.Settings{}, 111) {
		t.Error("a settings value with no Exemptions map at all must not panic or report exempt")
	}
}

// TestIsGroupAdmin pins the 2026-08-29 fix for "قفل فحش روی ادمین ها ...
// هم کار میکنه": a real Telegram admin (Snapshot.Admins) must be
// recognized as immune, the same shape as isExempt/isVIP above.
func TestIsGroupAdmin(t *testing.T) {
	admins := []groupsettings.Admin{
		{UserID: 111, Permissions: groupsettings.FullPermissions},
		{UserID: 222, Permissions: groupsettings.PermBan},
	}
	if !isGroupAdmin(admins, 111) {
		t.Error("111 should be recognized as a group admin")
	}
	if !isGroupAdmin(admins, 222) {
		t.Error("222 should be recognized as a group admin")
	}
	if isGroupAdmin(admins, 333) {
		t.Error("333 is not in the admin roster and must not be reported as admin")
	}
	if isGroupAdmin(nil, 111) {
		t.Error("a nil admin roster must not panic or report admin")
	}
}

func TestMatchFilter(t *testing.T) {
	settings := groupsettings.Settings{
		Filters: map[string]groupsettings.FilterEntry{
			"spam": {},
		},
	}
	if trigger, found := matchFilter(settings, "این یک پیام spam است"); !found || trigger != "spam" {
		t.Fatalf("matchFilter(spam) = (%q, %v), want match", trigger, found)
	}
	if _, found := matchFilter(settings, "پیام عادی"); found {
		t.Error("no trigger present — should not match")
	}
	if _, found := matchFilter(settings, ""); found {
		t.Error("empty text should never match")
	}
	if _, found := matchFilter(groupsettings.Settings{}, "anything"); found {
		t.Error("a settings value with no Filters map at all must not panic or report a match")
	}
}

func TestMatchMediaFilterUsesExactStableUniqueID(t *testing.T) {
	settings := groupsettings.Settings{MediaFilters: map[string]groupsettings.MediaFilterEntry{
		"stable-unique-id": {MediaType: "sticker"},
	}}
	if entry, found := matchMediaFilter(settings, "stable-unique-id"); !found || entry.MediaType != "sticker" {
		t.Fatalf("exact media identity did not match: (%+v, %v)", entry, found)
	}
	for _, id := range []string{"", "temporary-file-id", "STABLE-UNIQUE-ID", "stable-unique-id-copy"} {
		if _, found := matchMediaFilter(settings, id); found {
			t.Errorf("non-exact media identity %q matched", id)
		}
	}
}

func TestMatchFilter_BlocksPersianElongationEvasion(t *testing.T) {
	settings := groupsettings.Settings{Filters: map[string]groupsettings.FilterEntry{"سلام": {}}}
	for _, text := range []string{"سلاــــــــم", "سلاااام", "س\u200cلام", "سَلَام"} {
		if trigger, found := matchFilter(settings, text); !found || trigger != "سلام" {
			t.Errorf("matchFilter(%q) = (%q, %v), want سلام match", text, trigger, found)
		}
	}
	if _, found := matchFilter(settings, "سللام"); found {
		t.Error("a legitimate double letter must not be collapsed into سلام")
	}
}

func TestMatchFilter_NormalizesLegacyStoredTrigger(t *testing.T) {
	settings := groupsettings.Settings{Filters: map[string]groupsettings.FilterEntry{"سلاــــم": {}}}
	if _, found := matchFilter(settings, "سلام دوست من"); !found {
		t.Error("legacy non-normalized stored filter must still match canonical text")
	}
}

func TestMatchFilter_BlocksInsertedPunctuationAndEmoji(t *testing.T) {
	settings := groupsettings.Settings{Filters: map[string]groupsettings.FilterEntry{"سلام": {}}}
	for _, text := range []string{"س!لام", "س🔥لام", "س✅ل⚠️ا💥م", "قبل از س...لام بعدش"} {
		if _, found := matchFilter(settings, text); !found {
			t.Errorf("inserted punctuation/emoji bypassed filter: %q", text)
		}
	}
}

func TestMatchFilter_PunctuationBearingTriggerStaysExact(t *testing.T) {
	settings := groupsettings.Settings{Filters: map[string]groupsettings.FilterEntry{"C++": {}}}
	if _, found := matchFilter(settings, "I use C++ daily"); !found {
		t.Error("exact punctuation-bearing trigger did not match")
	}
	if _, found := matchFilter(settings, "plain c text"); found {
		t.Error("C++ filter degraded to a broad C filter")
	}
}

// TestMatchFilter_SubstringNotWordBoundary pins plan 004's step 3: matching
// is a plain case-insensitive substring check, not word-boundary — "spam"
// matches "antispammer" too. This is documented current intended behavior;
// if word-boundary or Rose-style prefix:/exact: matching modes are added
// later, this test must be updated deliberately, not silently broken.
func TestMatchFilter_SubstringNotWordBoundary(t *testing.T) {
	settings := groupsettings.Settings{
		Filters: map[string]groupsettings.FilterEntry{
			"spam": {},
		},
	}
	if _, found := matchFilter(settings, "this user is an antispammer"); !found {
		t.Error("matchFilter must match \"spam\" as a substring of \"antispammer\", not require a word boundary")
	}
}
