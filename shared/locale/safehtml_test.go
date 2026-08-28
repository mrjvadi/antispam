package locale

import (
	"strings"
	"testing"
)

func TestTSafeHTMLEscapesDynamicTextAndPreservesTemplateMarkup(t *testing.T) {
	// cmd.settings_confirm_value lost its trusted <b> markup in the
	// 2026-08-28 catalog restyle (arrow/bracket convention, no bold) — use
	// cmd.feat_line instead, which still wraps one of its two string args in
	// <b>, to keep exercising "template markup preserved, dynamic args
	// escaped" rather than a key whose format is free to keep changing.
	got := TSafeHTML(Fa, "cmd.feat_line", "نام <آزمایشی>", "A&B")
	if strings.Contains(got, "<آزمایشی>") || strings.Contains(got, "A&B") {
		t.Fatalf("dynamic HTML was not escaped: %q", got)
	}
	if !strings.Contains(got, "<b>") || !strings.Contains(got, "&lt;آزمایشی&gt;") || !strings.Contains(got, "A&amp;B") {
		t.Fatalf("trusted markup or escaped values missing: %q", got)
	}
}
