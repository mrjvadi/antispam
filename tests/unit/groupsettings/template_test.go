package groupsettings_test

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

// TestRenderTemplateEscapesUserControlledValues is a security regression
// test for plan 008 §8.5's explicit requirement: "HTML user-controlled
// باید escape شود... نباید به injection markup منجر شود." A user setting
// their Telegram first name to raw HTML must never let that markup reach
// a welcome message unescaped.
func TestRenderTemplateEscapesUserControlledValues(t *testing.T) {
	tpl := groupsettings.MessageTemplate{Text: "Hi {first_name}, welcome to {group_title}!"}
	vars := groupsettings.TemplateVars{
		FirstName:  `<script>alert(1)</script>`,
		UserID:     42,
		GroupTitle: `My "Group" & <b>Friends</b>`,
	}

	got := groupsettings.RenderTemplate(tpl, vars)

	if strings.Contains(got, "<script>") {
		t.Fatalf("rendered text contains unescaped script tag: %q", got)
	}
	if strings.Contains(got, "<b>Friends</b>") {
		t.Fatalf("rendered text contains unescaped group title markup: %q", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Fatalf("expected first_name to be HTML-escaped, got: %q", got)
	}
}

func TestRenderTemplateMention(t *testing.T) {
	tpl := groupsettings.MessageTemplate{Text: "Welcome {mention}!"}
	vars := groupsettings.TemplateVars{FirstName: "Ali", UserID: 123}

	got := groupsettings.RenderTemplate(tpl, vars)

	want := `Welcome <a href="tg://user?id=123">Ali</a>!`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRenderTemplateMentionFallsBackToUserID(t *testing.T) {
	tpl := groupsettings.MessageTemplate{Text: "{mention}"}
	got := groupsettings.RenderTemplate(tpl, groupsettings.TemplateVars{UserID: 999})
	want := `<a href="tg://user?id=999">999</a>`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestMessageTemplateIsEmpty(t *testing.T) {
	if !(groupsettings.MessageTemplate{}).IsEmpty() {
		t.Fatal("zero-value template should be empty")
	}
	if (groupsettings.MessageTemplate{Text: "hi"}).IsEmpty() {
		t.Fatal("template with text should not be empty")
	}
	if (groupsettings.MessageTemplate{FileID: "abc"}).IsEmpty() {
		t.Fatal("template with only media should not be empty")
	}
	if (groupsettings.MessageTemplate{Buttons: []groupsettings.TemplateButton{{Text: "x", URL: "https://x"}}}).IsEmpty() {
		t.Fatal("template with only a button should not be empty")
	}
}
