package cmdhandler

import "testing"

func repeatRune(r rune, n int) string {
	out := make([]rune, n)
	for i := range out {
		out[i] = r
	}
	return string(out)
}

func TestValidGroupTitle(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		ok   bool
	}{
		{"trims and accepts a normal title", "  My Group  ", true},
		{"rejects empty", "", false},
		{"rejects whitespace-only", "   ", false},
		{"accepts exactly 128 chars", repeatRune('a', 128), true},
		{"rejects 129 chars", repeatRune('a', 129), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, ok := validGroupTitle(c.raw)
			if ok != c.ok {
				t.Errorf("validGroupTitle(%q) ok = %v, want %v", c.raw, ok, c.ok)
			}
		})
	}
}

func TestValidGroupTitle_TrimsSurroundingWhitespace(t *testing.T) {
	title, ok := validGroupTitle("  hello world  ")
	if !ok {
		t.Fatal("expected valid")
	}
	if title != "hello world" {
		t.Errorf("title = %q, want %q", title, "hello world")
	}
}
