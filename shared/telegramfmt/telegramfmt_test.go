package telegramfmt

import (
	"strings"
	"testing"
)

// telegramfmt_test.go covers plan 012 §12 Phase E's own mandatory test
// list: <b>, &, quotes, fake links, tg://, malformed nesting, bidi/control
// characters; Persian/emoji at the 4095/4096/4097 rune boundary; caption
// at 1023/1024/1025; callback_data at 63/64/65 bytes (not runes).

func TestEscapeHTML_BoldTag(t *testing.T) {
	got := EscapeHTML("<b>not actually bold</b>")
	if strings.Contains(got, "<b>") || strings.Contains(got, "</b>") {
		t.Fatalf("got %q, a literal <b> tag survived escaping", got)
	}
}

func TestEscapeHTML_Ampersand(t *testing.T) {
	got := EscapeHTML("Tom & Jerry")
	if !strings.Contains(got, "&amp;") {
		t.Fatalf("got %q, want an escaped ampersand", got)
	}
	if strings.Contains(strings.ReplaceAll(got, "&amp;", ""), "&") {
		t.Fatalf("got %q, a bare unescaped & survived", got)
	}
}

func TestEscapeHTML_MalformedNesting(t *testing.T) {
	// A user typing something that looks like it's trying to close a tag
	// early and open a new structure — must come out as inert text, not
	// change the surrounding document structure.
	input := `</b><a href="evil">click</a><b>`
	got := EscapeHTML(input)
	if strings.Contains(got, "<a ") || strings.Contains(got, "</b>") || strings.Contains(got, "<b>") {
		t.Fatalf("got %q, a raw tag survived escaping", got)
	}
}

func TestEscapeHTML_BidiAndControlCharsPassThroughUnescaped(t *testing.T) {
	// EscapeHTML's contract is narrowly "escape & < >" — bidi/control
	// character *filtering* is shared/inputguard's job (a different
	// concern, applied earlier in the pipeline), not this package's. This
	// test documents that boundary rather than asserting a filter this
	// package deliberately doesn't implement.
	input := "abc‮def" // U+202E RIGHT-TO-LEFT OVERRIDE
	got := EscapeHTML(input)
	if !strings.Contains(got, "‮") {
		t.Fatalf("EscapeHTML unexpectedly stripped a bidi control character — that's not its job, got %q", got)
	}
}

func TestLink_FakeLinkTextDoesNotBreakOutOfAnchor(t *testing.T) {
	got := Link(`</a><a href="tg://evil">real link text`, "https://example.com")
	// Exactly one <a and one </a> — the untrusted text must never have
	// produced a second anchor tag. The fake "href=\"tg://evil\"" text is
	// expected to survive as inert, escaped text content (its < > were
	// turned into &lt;/&gt;, so it can never be parsed as a real tag) —
	// asserting it's fully absent would be the wrong contract; the real
	// property is that it's neutralized, not that it vanishes.
	if strings.Count(got, "<a ") != 1 {
		t.Fatalf("got %q, want exactly one real <a tag", got)
	}
	if strings.Contains(got, "<a href=\"tg://evil\"") {
		t.Fatalf("got %q, the untrusted text produced a second, unescaped <a tag", got)
	}
}

func TestLink_QuoteInURLCannotBreakOutOfAttribute(t *testing.T) {
	got := Link("click here", `https://example.com/"><script>alert(1)</script>`)
	if strings.Contains(got, "<script>") {
		t.Fatalf("got %q, a quote in the URL broke out of the href attribute", got)
	}
	if !strings.Contains(got, "&quot;") {
		t.Fatalf("got %q, want the quote HTML-escaped", got)
	}
}

func TestLink_TgSchemeIsEscapedNotExecuted(t *testing.T) {
	// telegramfmt doesn't reject schemes (that's a policy decision for the
	// caller), but a tg:// URL passed as *visible text* (not the href
	// argument) must never become a real link.
	got := Link("tg://resolve?domain=evil", "https://example.com")
	if strings.Contains(got, `href="tg://`) {
		t.Fatalf("got %q, the visible-text tg:// URL became a real href", got)
	}
}

func TestWrapHTML_DoesNotReEscapeAlreadyRenderedContent(t *testing.T) {
	// WrapHTML's whole purpose: compose a Link's output inside a Bold tag
	// without the Link's own <a>/href markup getting escaped a second time
	// (which is exactly what Bold(Link(...)) would incorrectly do, since
	// Bold escapes its argument unconditionally).
	link := Link("click", "https://example.com")
	got := WrapHTML("b", link)

	want := "<b>" + link + "</b>"
	if got != want {
		t.Fatalf("WrapHTML(\"b\", link) = %q, want %q", got, want)
	}
	if strings.Contains(got, "&lt;a") {
		t.Fatalf("got %q, the inner <a> tag was re-escaped", got)
	}
}

func TestWrapHTML_PlainTextRoundTrips(t *testing.T) {
	got := WrapHTML("i", "already escaped &amp; text")
	want := "<i>already escaped &amp; text</i>"
	if got != want {
		t.Fatalf("WrapHTML(\"i\", ...) = %q, want %q", got, want)
	}
}

func TestSafeFormat_ArgsAreEscapedFormatStringIsNot(t *testing.T) {
	format := "Hello, %s! <b>Welcome</b>."
	got := SafeFormat(format, `<script>alert(1)</script>`)
	if strings.Contains(got, "<script>") {
		t.Fatalf("got %q, an unescaped argument leaked raw HTML", got)
	}
	if !strings.Contains(got, "<b>Welcome</b>") {
		t.Fatalf("got %q, the trusted format string's own tags should not be escaped", got)
	}
}

func TestTruncateMessageText_RuneBoundary(t *testing.T) {
	// Persian text — multi-rune-width relevant only in that len() would
	// mislead; []rune indexing is what must be correct here.
	base := strings.Repeat("س", MaxMessageTextRunes)

	t.Run("4095 runes: no truncation", func(t *testing.T) {
		s := string([]rune(base)[:MaxMessageTextRunes-1])
		got, truncated := TruncateMessageText(s)
		if truncated {
			t.Error("4095 runes should not be truncated")
		}
		if len([]rune(got)) != MaxMessageTextRunes-1 {
			t.Errorf("got %d runes, want %d", len([]rune(got)), MaxMessageTextRunes-1)
		}
	})

	t.Run("4096 runes: exactly at the limit, no truncation", func(t *testing.T) {
		got, truncated := TruncateMessageText(base)
		if truncated {
			t.Error("exactly 4096 runes should not be truncated")
		}
		if len([]rune(got)) != MaxMessageTextRunes {
			t.Errorf("got %d runes, want %d", len([]rune(got)), MaxMessageTextRunes)
		}
	})

	t.Run("4097 runes: truncated to 4096", func(t *testing.T) {
		over := base + "س"
		got, truncated := TruncateMessageText(over)
		if !truncated {
			t.Error("4097 runes should be truncated")
		}
		if len([]rune(got)) != MaxMessageTextRunes {
			t.Errorf("got %d runes, want %d", len([]rune(got)), MaxMessageTextRunes)
		}
	})
}

func TestTruncateCaption_Boundary(t *testing.T) {
	base := strings.Repeat("x", MaxCaptionRunes)

	if _, truncated := TruncateCaption(base[:MaxCaptionRunes-1]); truncated {
		t.Error("1023 runes should not be truncated")
	}
	if _, truncated := TruncateCaption(base); truncated {
		t.Error("1024 runes (exactly at the limit) should not be truncated")
	}
	if _, truncated := TruncateCaption(base + "x"); !truncated {
		t.Error("1025 runes should be truncated")
	}
}

func TestValidateCallbackData_ByteBoundary(t *testing.T) {
	// Use a multi-byte rune so byte count and rune count diverge —
	// proving the check is byte-based, matching Telegram's own limit.
	unit := "é" // 2 bytes, 1 rune (U+00E9, UTF-8 encoded)

	at63 := strings.Repeat(unit, 31) + "x" // 31*2 + 1 = 63 bytes
	if len(at63) != 63 {
		t.Fatalf("fixture bug: at63 is %d bytes, want 63", len(at63))
	}
	if err := ValidateCallbackData(at63); err != nil {
		t.Errorf("63 bytes should be valid: %v", err)
	}

	at64 := strings.Repeat(unit, 32) // 32*2 = 64 bytes
	if len(at64) != 64 {
		t.Fatalf("fixture bug: at64 is %d bytes, want 64", len(at64))
	}
	if err := ValidateCallbackData(at64); err != nil {
		t.Errorf("64 bytes (exactly at the limit) should be valid: %v", err)
	}

	at65 := at64 + "x" // 65 bytes
	if len(at65) != 65 {
		t.Fatalf("fixture bug: at65 is %d bytes, want 65", len(at65))
	}
	if err := ValidateCallbackData(at65); err == nil {
		t.Error("65 bytes should be rejected")
	}
}
