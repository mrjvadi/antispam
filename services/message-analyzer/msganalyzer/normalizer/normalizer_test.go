package normalizer

import "testing"

// TestDigitMasking_PersianAndArabicIndic proves the exact gap
// tests/unit/analyzer/persian_corpus_test.go's TestPersian_DigitsNotMasked
// documented against the legacy pipeline is closed here: ASCII, Persian,
// and Arabic-Indic digit runs all mask to the same placeholder.
func TestDigitMasking_PersianAndArabicIndic(t *testing.T) {
	ascii := Build("call 09123456789 now").DigitMasked
	persian := Build("call ۰۹۱۲۳۴۵۶۷۸۹ now").DigitMasked
	arabicIndic := Build("call ٠٩١٢٣٤٥٦٧٨٩ now").DigitMasked

	if ascii != "call 0 now" {
		t.Fatalf("ASCII digit masking: got %q", ascii)
	}
	if persian != ascii {
		t.Errorf("Persian digits should mask identically to ASCII: got %q, want %q", persian, ascii)
	}
	if arabicIndic != ascii {
		t.Errorf("Arabic-Indic digits should mask identically to ASCII: got %q, want %q", arabicIndic, ascii)
	}
}

// TestLetterFold_ArabicToPersian proves the second gap
// tests/unit/analyzer/persian_corpus_test.go's
// TestPersian_ArabicVsPersianLetterVariantsDoNotCollide documented is
// closed: the same word spelled with Arabic Yeh/Kaf now canonicalizes
// identically to the Persian-native spelling.
func TestLetterFold_ArabicToPersian(t *testing.T) {
	persianForm := Build("کتاب من اینجاست").Canonical
	arabicForm := Build("كتاب من اينجاست").Canonical

	if persianForm != arabicForm {
		t.Errorf("Arabic/Persian letter variants should fold to the same canonical form: %q vs %q", persianForm, arabicForm)
	}
}

// TestDiacriticsStripped proves the third gap
// tests/unit/analyzer/persian_corpus_test.go's
// TestPersian_DiacriticsNotStripped documented is closed.
func TestDiacriticsStripped(t *testing.T) {
	plain := Build("بسم الله الرحمن الرحیم").Canonical
	diacritized := Build("بِسْمِ اللَّهِ الرَّحْمَنِ الرَّحِیمِ").Canonical

	if plain != diacritized {
		t.Errorf("diacritics should be stripped so both forms canonicalize identically: %q vs %q", plain, diacritized)
	}
}

// TestZWNJStillCollapses proves the shadow pipeline didn't regress the
// one behavior Phase A confirmed was already correct — ZWNJ collapses in
// the detection view exactly like the legacy pipeline.
func TestZWNJStillCollapses(t *testing.T) {
	withZWNJ := Build("این پیام می" + "‌" + "شود").Canonical
	withoutZWNJ := Build("این پیام میشود").Canonical

	if withZWNJ != withoutZWNJ {
		t.Errorf("ZWNJ should still collapse in the canonical/detection view: %q vs %q", withZWNJ, withoutZWNJ)
	}
}

func TestWhitespaceCollapse(t *testing.T) {
	got := Build("  hello   world  ").Canonical
	want := "hello world"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestCompactRemovesAllWhitespace(t *testing.T) {
	got := Build("h e l l o").Compact
	want := "hello"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTokens(t *testing.T) {
	tokens := Build("سلام دنیا زیبا").Tokens
	if len(tokens) != 3 {
		t.Fatalf("got %d tokens, want 3: %v", len(tokens), tokens)
	}
}

func TestCaseFold(t *testing.T) {
	got := Build("HELLO World").Canonical
	want := "hello world"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
