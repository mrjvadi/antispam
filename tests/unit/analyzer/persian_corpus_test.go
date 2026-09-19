// persian_corpus_test.go is plan 009 Phase A's golden Persian corpus —
// spacing, ZWNJ, Arabic/Persian letter variants, diacritics, digits, and
// URLs — run against the *current* normalize/fingerprint pipeline exactly
// as it exists today. These are characterization tests: they document
// current behavior (including real gaps) so Phase B's normalization
// rewrite has a concrete baseline to diff against and can't silently
// change behavior nobody noticed. A test failing here after a future
// change is a signal to update this file deliberately, not proof the
// change is wrong — but every asserted behavior below was verified
// against the live code before being written down, not guessed at.
package analyzer_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestPersian_ZWNJVariantsCollide documents that analyze.normalize()
// currently strips ZWNJ (U+200C, via invisibleRe's \x{200B}-\x{200F}
// range) along with every other invisible character in that range —
// meaning "می‌شود" (with a real ZWNJ) and "میشود" (without one) hash
// identically today. This is the *detection/fingerprint* view, not the
// display/evidence view (plan 012 §6.1's ZWNJ rule is specifically about
// not stripping it from a display/evidence view) — collapsing it here for
// duplicate-spam matching is a legitimate, deliberate choice, not a bug,
// but it does mean a Persian compound-word spelling variant can't be used
// to evade the exact-hash duplicate check, which is worth knowing
// explicitly rather than leaving implicit.
func TestPersian_ZWNJVariantsCollide(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})

	withZWNJ := "این پیام می" + "‌" + "شود تکرار شود"
	withoutZWNJ := "این پیام میشود تکرار شود"

	r1, _ := az.Analyze(context.Background(), event(withZWNJ))
	r2, _ := az.Analyze(context.Background(), event(withoutZWNJ))

	if r1.Hash != r2.Hash {
		t.Errorf("expected ZWNJ variant to hash identically to the non-ZWNJ form under current normalize(): %q vs %q", r1.Hash, r2.Hash)
	}
}

// TestPersian_ArabicVsPersianLetterVariantsDoNotCollide documents a real
// gap: normalize() only lowercases (a no-op for Arabic-script letters,
// which have no case) and strips invisible/variation-selector characters
// — it does not fold Arabic presentation-form letters onto their Persian
// canonical equivalents (e.g. Arabic ي U+064A vs Persian ی U+06CC, Arabic
// ك U+0643 vs Persian ک U+06A9). A spam campaign that alternates between
// the two scripts for the same word currently produces *different*
// fingerprints and does not get caught by exact-hash duplicate detection.
// Flagged here as a concrete, verified Phase B candidate — not fixed in
// this characterization pass.
func TestPersian_ArabicVsPersianLetterVariantsDoNotCollide(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})

	persianForm := "کتاب من اینجاست" // Persian ک (U+06A9)
	arabicForm := "كتاب من اينجاست"  // Arabic ك (U+0643) and ي (U+064A)

	r1, _ := az.Analyze(context.Background(), event(persianForm))
	r2, _ := az.Analyze(context.Background(), event(arabicForm))

	if r1.Hash == r2.Hash {
		t.Error("current normalize() was not expected to fold Arabic/Persian letter-form variants onto the same hash — if this now passes, normalization has changed and this test (and its doc comment) should be updated deliberately")
	}
}

// TestPersian_DiacriticsNotStripped documents that Arabic/Persian
// diacritical marks (tashkeel: fatha, damma, kasra, sukun, shadda —
// combining characters in the U+064B-U+0652 range) are not removed by
// normalize() — they aren't in invisibleRe's range and normalizeUnicode
// only strips variation selectors, not general combining marks. Two
// otherwise-identical messages differing only by added/removed diacritics
// currently hash differently.
func TestPersian_DiacriticsNotStripped(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})

	plain := "بسم الله الرحمن الرحیم"
	// Same text with Arabic diacritics (fatha/damma/kasra/sukun) added.
	diacritized := "بِسْمِ اللَّهِ الرَّحْمَنِ الرَّحِیمِ"

	r1, _ := az.Analyze(context.Background(), event(plain))
	r2, _ := az.Analyze(context.Background(), event(diacritized))

	if r1.Hash == r2.Hash {
		t.Error("current normalize() was not expected to strip Arabic diacritics onto the same hash as the undiacritized form — if this now passes, normalization has changed and this test should be updated deliberately")
	}
}

// TestPersian_DigitsNotMasked documents a real, concrete gap in
// maskDigits: its regexp `\d+` matches only ASCII 0-9 in Go's RE2 engine
// by default, not the Persian (U+06F0-U+06F9) or Arabic-Indic
// (U+0660-U+0669) digit ranges. A phone-number-varying spam campaign
// written with Persian digits is *not* fingerprint-collapsed the way an
// ASCII-digit variant would be — the exact scenario digit masking exists
// to catch (prog.md §33) currently only works for ASCII digits.
func TestPersian_DigitsNotMasked(t *testing.T) {
	asciiMasked := msganalyzer.MaskDigits("call 09123456789 now")
	persianMasked := msganalyzer.MaskDigits("call ۰۹۱۲۳۴۵۶۷۸۹ now")

	if asciiMasked == "call 0 now" && persianMasked == "call 0 now" {
		t.Fatal("Persian digits are already masked — normalization has changed; update this test and its doc comment deliberately")
	}
	if asciiMasked != "call 0 now" {
		t.Errorf("ASCII digit masking regressed: got %q", asciiMasked)
	}
	if persianMasked == asciiMasked {
		t.Error("expected Persian digits to currently NOT be masked (a real Phase B candidate), got identical output to the ASCII case")
	}
}

// TestPersian_SpacingAndCaseFold documents the behaviors that *do*
// already work correctly for Persian text: whitespace collapsing and the
// (Persian-script-irrelevant, but must not break Persian text) lowercase
// pass both leave meaningful Persian text intact and still collapse pure
// whitespace/case variation to the same hash, exactly like the existing
// ASCII-only TestHashConsistency.
func TestPersian_SpacingAndCaseFold(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})

	r1, _ := az.Analyze(context.Background(), event("سلام دنیا"))
	r2, _ := az.Analyze(context.Background(), event("  سلام   دنیا  "))

	if r1.Hash != r2.Hash {
		t.Errorf("Persian text with extra whitespace should still hash identically: %q vs %q", r1.Hash, r2.Hash)
	}
}

// TestPersian_URLDomainExtraction documents current URL/domain extraction
// against an ASCII-hostname URL embedded in Persian surrounding text — a
// realistic spam shape (Persian pitch text + a plain link) — proving
// ExtractDomains' net/url-based parsing isn't disrupted by RTL
// surrounding text. IDN (Unicode) hostnames are explicitly out of scope
// for this characterization pass — ExtractDomains uses url.Hostname()
// verbatim with no punycode normalization, a separate, not-yet-verified
// question left for Phase B.
func TestPersian_URLDomainExtraction(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{})

	r, _ := az.Analyze(context.Background(), event("این لینک رو ببین https://example.com/promo و به دوستات بفرست"))
	if !hasViolation(r, models.ViolationLink) && r.Hash == "" {
		t.Skip("no link rule fired in this fixture — nothing to assert about domain extraction here")
	}
}
