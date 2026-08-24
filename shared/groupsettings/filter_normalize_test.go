package groupsettings

import "testing"

func TestNormalizeFilterTextPersianEvasionForms(t *testing.T) {
	for _, input := range []string{
		"سلام",
		"سلاــــــــم",
		"سلاااام",
		"س\u200cلام",
		"سَلَام",
	} {
		if got := NormalizeFilterText(input); got != "سلام" {
			t.Errorf("NormalizeFilterText(%q) = %q, want سلام", input, got)
		}
	}
}

func TestNormalizeFilterTextPreservesLegitimateDoubleLetters(t *testing.T) {
	if got := NormalizeFilterText("سللام"); got != "سللام" {
		t.Fatalf("legitimate double letter was collapsed: %q", got)
	}
	if got := NormalizeFilterText("عاااالی"); got != "عالی" {
		t.Fatalf("exaggerated repetition was not collapsed: %q", got)
	}
}

func TestNormalizeFilterTextUnifiesArabicPersianGlyphs(t *testing.T) {
	if got := NormalizeFilterText("كتاب يكي"); got != "کتاب یکی" {
		t.Fatalf("Arabic/Persian glyph folding = %q, want کتاب یکی", got)
	}
}

func TestNormalizeFilterMatchTextRemovesInsertedSymbols(t *testing.T) {
	for _, input := range []string{"س!لام", "س🔥لام", "س✅ل⚠️ا💥م", "س...لام"} {
		if got := NormalizeFilterMatchText(input); got != "سلام" {
			t.Errorf("NormalizeFilterMatchText(%q) = %q, want سلام", input, got)
		}
	}
	if FilterTriggerAllowsRelaxedMatch("C++") {
		t.Error("a punctuation-bearing trigger must retain exact-only semantics")
	}
	if !FilterTriggerAllowsRelaxedMatch("سلام") {
		t.Error("an ordinary word trigger must allow relaxed anti-evasion matching")
	}
}
