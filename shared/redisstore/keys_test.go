package redisstore

import (
	"strings"
	"testing"
)

func TestSanitizeKeyComponent_ShortCleanValuePassesThrough(t *testing.T) {
	got := sanitizeKeyComponent("normal_username")
	if got != "normal_username" {
		t.Errorf("got %q, want passthrough for a short, clean value", got)
	}
}

func TestSanitizeKeyComponent_TooLongIsDigested(t *testing.T) {
	long := strings.Repeat("x", maxKeyComponentLen+1)
	got := sanitizeKeyComponent(long)
	if got == long {
		t.Error("an over-length component was not digested")
	}
	if len(got) > maxKeyComponentLen {
		t.Errorf("digested output is %d bytes, want it bounded", len(got))
	}
}

func TestSanitizeKeyComponent_DelimiterIsDigested(t *testing.T) {
	// A raw ":" would let this component's value masquerade as an extra
	// key segment, colliding with this store's own delimiter convention.
	got := sanitizeKeyComponent("evil:injected:segments")
	if strings.Contains(got, "evil:injected:segments") {
		t.Error("a component containing the store's own ':' delimiter was not digested")
	}
}

func TestSanitizeKeyComponent_ControlCharsAreDigested(t *testing.T) {
	for _, bad := range []string{"a\x00b", "a\nb", "a\rb"} {
		got := sanitizeKeyComponent(bad)
		if got == bad {
			t.Errorf("a component containing a control character was not digested: %q", bad)
		}
	}
}

func TestSanitizeKeyComponent_DeterministicAndCollisionAvoiding(t *testing.T) {
	a := sanitizeKeyComponent(strings.Repeat("a", 100))
	b := sanitizeKeyComponent(strings.Repeat("a", 100))
	c := sanitizeKeyComponent(strings.Repeat("b", 100))

	if a != b {
		t.Error("sanitizeKeyComponent is not deterministic for the same input")
	}
	if a == c {
		t.Error("two different over-length values produced the same sanitized component")
	}
}

func TestSanitizeKeyComponent_ExactlyAtLengthLimitPassesThrough(t *testing.T) {
	exact := strings.Repeat("x", maxKeyComponentLen)
	if got := sanitizeKeyComponent(exact); got != exact {
		t.Errorf("a component exactly at the length limit should pass through unchanged, got %q", got)
	}
}
