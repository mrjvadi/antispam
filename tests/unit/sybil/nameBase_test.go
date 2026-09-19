package sybil_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/services/sybil-detection/sybil"
)

func TestNameBase(t *testing.T) {
	tests := []struct{ in, want string }{
		{"user123", "user"},
		{"User456", "user"}, // case-insensitive
		{"  spaced_out_99  ", "spaced_out"},
		{"nodigits", "nodigits"},
		{"12345", ""}, // all digits — no meaningful base
		{"___", ""},   // all underscores — no meaningful base
		{"", ""},
	}
	for _, tt := range tests {
		if got := sybil.NameBase(tt.in); got != tt.want {
			t.Errorf("NameBase(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// The whole point of nameBase: a batch of raid-bot accounts sharing a
// prefix with varying numeric suffixes must all collapse to the same base.
func TestNameBase_RaidBatchCollides(t *testing.T) {
	names := []string{"spammer001", "spammer002", "spammer999"}
	base := sybil.NameBase(names[0])
	for _, n := range names[1:] {
		if got := sybil.NameBase(n); got != base {
			t.Fatalf("NameBase(%q) = %q, want %q (same base as %q)", n, got, base, names[0])
		}
	}
}
