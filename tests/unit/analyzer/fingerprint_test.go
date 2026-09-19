package analyzer_test

import (
	"strconv"
	"testing"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer"
)

func TestMaskDigits(t *testing.T) {
	tests := []struct{ in, want string }{
		{"call 09123456789 now", "call 0 now"},
		{"no digits here", "no digits here"},
		{"price 100 or 200", "price 0 or 0"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := msganalyzer.MaskDigits(tt.in); got != tt.want {
			t.Errorf("MaskDigits(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// The whole point of digit-masking: two campaign messages that only vary
// the phone number/amount must fold onto the same masked text.
func TestMaskDigits_CampaignVariantsCollide(t *testing.T) {
	a := msganalyzer.MaskDigits("contact 09123456789 for a deal")
	b := msganalyzer.MaskDigits("contact 09999999999 for a deal")
	if a != b {
		t.Fatalf("digit-varying campaign messages should mask identically: %q vs %q", a, b)
	}
}

func TestSimHash64_IdenticalTextSameHash(t *testing.T) {
	h1 := msganalyzer.SimHash64("this is a spam message about crypto")
	h2 := msganalyzer.SimHash64("this is a spam message about crypto")
	if h1 != h2 {
		t.Fatalf("identical text produced different SimHash: %d vs %d", h1, h2)
	}
}

func TestSimHash64_EmptyTextIsZero(t *testing.T) {
	if got := msganalyzer.SimHash64(""); got != 0 {
		t.Fatalf("SimHash64(\"\") = %d, want 0", got)
	}
}

func TestSimHashHex_MatchesSimHash64(t *testing.T) {
	// SimHashHex is just the hex rendering of SimHash64 — not a second,
	// independent hash — so it must always agree with the numeric form.
	text := "hello world"
	want := strconv.FormatUint(msganalyzer.SimHash64(text), 16)
	if got := msganalyzer.SimHashHex(text); got != want {
		t.Fatalf("SimHashHex(%q) = %q, want %q (hex of SimHash64)", text, got, want)
	}
}

func TestDomainSignature(t *testing.T) {
	if got := msganalyzer.DomainSignature(nil); got != "" {
		t.Fatalf("DomainSignature(nil) = %q, want empty", got)
	}
	// Sorted regardless of input order, so the same set of domains always
	// produces the same signature for cross-group matching.
	a := msganalyzer.DomainSignature([]string{"b.com", "a.com"})
	b := msganalyzer.DomainSignature([]string{"a.com", "b.com"})
	if a != b {
		t.Fatalf("DomainSignature not order-independent: %q vs %q", a, b)
	}
	if a != "a.com,b.com" {
		t.Fatalf("DomainSignature = %q, want %q", a, "a.com,b.com")
	}
}
