package locale

import (
	"strings"
	"testing"
)

func TestTSafeHTMLEscapesDynamicTextAndPreservesTemplateMarkup(t *testing.T) {
	got := TSafeHTML(Fa, "cmd.settings_confirm_value", "نام <آزمایشی>", "A&B")
	if strings.Contains(got, "<آزمایشی>") || strings.Contains(got, "A&B") {
		t.Fatalf("dynamic HTML was not escaped: %q", got)
	}
	if !strings.Contains(got, "<b>") || !strings.Contains(got, "&lt;آزمایشی&gt;") || !strings.Contains(got, "A&amp;B") {
		t.Fatalf("trusted markup or escaped values missing: %q", got)
	}
}
