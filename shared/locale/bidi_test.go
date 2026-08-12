package locale

import (
	"strings"
	"testing"
)

func TestStripBidiControls_NoControlsUnchanged(t *testing.T) {
	in := "hello جهان 123"
	if got := StripBidiControls(in); got != in {
		t.Errorf("StripBidiControls(%q) = %q, want unchanged", in, got)
	}
}

func TestStripBidiControls_RemovesEveryControlCharacter(t *testing.T) {
	poisoned := "abc" + bidiRLO + "def" + bidiPDI + "ghi" + bidiLRM + bidiRLM + bidiALM +
		bidiLRI + bidiRLI + bidiFSI + bidiLRE + bidiRLE + bidiPDF + bidiLRO
	got := StripBidiControls(poisoned)
	if got != "abcdefghi" {
		t.Errorf("StripBidiControls did not strip all controls: got %q", got)
	}
	for _, c := range []string{bidiLRM, bidiRLM, bidiALM, bidiLRI, bidiRLI, bidiFSI, bidiPDI, bidiLRE, bidiRLE, bidiPDF, bidiLRO, bidiRLO} {
		if strings.Contains(got, c) {
			t.Errorf("StripBidiControls left a control character in output: %q", got)
		}
	}
}

func TestIsolateBidi_WrapsInFSIAndPDI(t *testing.T) {
	got := IsolateBidi("user123")
	want := bidiFSI + "user123" + bidiPDI
	if got != want {
		t.Errorf("IsolateBidi(%q) = %q, want %q", "user123", got, want)
	}
}

func TestIsolateBidi_StripsUserSuppliedControlsFirst(t *testing.T) {
	// A malicious "username" that tries to smuggle an RLO to reorder
	// surrounding trusted text must have it stripped, not just isolated
	// alongside its own content.
	malicious := bidiRLO + "evil" + bidiPDF
	got := IsolateBidi(malicious)
	want := bidiFSI + "evil" + bidiPDI
	if got != want {
		t.Errorf("IsolateBidi(%q) = %q, want %q (embedded controls stripped)", malicious, got, want)
	}
}
