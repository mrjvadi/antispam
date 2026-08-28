package cmdhandler

import "testing"

// federation_test.go pins handleJoinFedCommand's new /joinfed argument
// parsing — a UX fix (direct user feedback: "شناسه از ۱ نباشه بیاد یه
// UUID ۱۰ کاراکتری") that replaced a bare sequential integer id
// (commands.ParseInt) with federations.public_id, a random ~10-character
// code. parseJoinFedCode is factored out of handleJoinFedCommand
// specifically so this behavior is testable without a live
// Handler/pgstore.Store — see shared/pgstore/federation_test.go's own doc
// comment for the same "factor out for testability" reasoning applied to
// the id-generation side of this fix.

func TestParseJoinFedCode(t *testing.T) {
	cases := []struct {
		name     string
		args     string
		wantCode string
		wantOK   bool
	}{
		{"typical code", "fK7dQ9xR2m", "fK7dQ9xR2m", true},
		{"surrounding whitespace trimmed", "  fK7dQ9xR2m  ", "fK7dQ9xR2m", true},
		{"empty args", "", "", false},
		{"whitespace-only args", "   ", "", false},
		// The whole point of this fix: a bare integer must not be treated
		// specially — it's just an (almost certainly invalid) code now,
		// same as any other string. Whether it resolves to a real
		// federation is GetFederationByPublicID's job, not parsing's.
		{"a bare integer is passed through unchanged, not rejected", "1", "1", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, ok := parseJoinFedCode(c.args)
			if code != c.wantCode || ok != c.wantOK {
				t.Errorf("parseJoinFedCode(%q) = (%q, %v), want (%q, %v)", c.args, code, ok, c.wantCode, c.wantOK)
			}
		})
	}
}
