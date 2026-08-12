package locale

import "testing"

func TestPluralCategoryFor(t *testing.T) {
	cases := []struct {
		lang Lang
		n    int
		want PluralCategory
	}{
		{Fa, 0, PluralOther},
		{Fa, 1, PluralOther},
		{Fa, 2, PluralOther},
		{Fa, 100, PluralOther},
		{En, 1, PluralOne},
		{En, 0, PluralOther},
		{En, 2, PluralOther},
		{En, -1, PluralOther},
		{Lang("xx"), 1, PluralOne}, // unshipped locale falls back to one/other
		{Lang("xx"), 2, PluralOther},
	}
	for _, c := range cases {
		if got := PluralCategoryFor(c.lang, c.n); got != c.want {
			t.Errorf("PluralCategoryFor(%q, %d) = %q, want %q", c.lang, c.n, got, c.want)
		}
	}
}

func TestFormatPlural(t *testing.T) {
	forms := PluralForms{
		PluralOne:   "%d پیام",
		PluralOther: "%d پیام",
	}
	got, ok := FormatPlural(Fa, 5, forms)
	if !ok || got != "5 پیام" {
		t.Errorf("FormatPlural(Fa, 5) = %q, %v, want %q, true", got, ok, "5 پیام")
	}

	enForms := PluralForms{
		PluralOne:   "%d file",
		PluralOther: "%d files",
	}
	if got, ok := FormatPlural(En, 1, enForms); !ok || got != "1 file" {
		t.Errorf("FormatPlural(En, 1) = %q, %v, want %q, true", got, ok, "1 file")
	}
	if got, ok := FormatPlural(En, 5, enForms); !ok || got != "5 files" {
		t.Errorf("FormatPlural(En, 5) = %q, %v, want %q, true", got, ok, "5 files")
	}
}

func TestFormatPlural_MissingCategoryFallsBackToOther(t *testing.T) {
	forms := PluralForms{PluralOther: "%d items"}
	got, ok := FormatPlural(En, 1, forms)
	if !ok || got != "1 items" {
		t.Errorf("FormatPlural fallback = %q, %v, want %q, true", got, ok, "1 items")
	}
}

func TestFormatPlural_MissingOtherFails(t *testing.T) {
	forms := PluralForms{PluralOne: "%d item"}
	if _, ok := FormatPlural(En, 5, forms); ok {
		t.Error("FormatPlural should fail when forms has no PluralOther entry for a resolved-other count")
	}
}
