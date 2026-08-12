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

func TestMatchFilter(t *testing.T) {
	settings := groupsettings.Settings{
		Filters: map[string]groupsettings.FilterEntry{
			"spam": {Content: "این پیام اسپم است"},
		},
	}
	if content, found := matchFilter(settings, "این یک پیام spam است"); !found || content != "این پیام اسپم است" {
		t.Fatalf("matchFilter(spam) = (%q, %v), want match", content, found)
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

// TestMatchFilter_SubstringNotWordBoundary pins plan 004's step 3: matching
// is a plain case-insensitive substring check, not word-boundary — "spam"
// matches "antispammer" too. This is documented current intended behavior;
// if word-boundary or Rose-style prefix:/exact: matching modes are added
// later, this test must be updated deliberately, not silently broken.
func TestMatchFilter_SubstringNotWordBoundary(t *testing.T) {
	settings := groupsettings.Settings{
		Filters: map[string]groupsettings.FilterEntry{
			"spam": {Content: "این پیام اسپم است"},
		},
	}
	if _, found := matchFilter(settings, "this user is an antispammer"); !found {
		t.Error("matchFilter must match \"spam\" as a substring of \"antispammer\", not require a word boundary")
	}
}
