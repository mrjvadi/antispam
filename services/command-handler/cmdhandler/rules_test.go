package cmdhandler

import "testing"

func TestParseTemplateArgs(t *testing.T) {
	t.Run("text only", func(t *testing.T) {
		text, buttons := parseTemplateArgs("Welcome to the group!")
		if text != "Welcome to the group!" || len(buttons) != 0 {
			t.Fatalf("got (%q, %v)", text, buttons)
		}
	})

	t.Run("text plus one button", func(t *testing.T) {
		text, buttons := parseTemplateArgs("Welcome!\nRules|https://example.com/rules")
		if text != "Welcome!" {
			t.Fatalf("text = %q", text)
		}
		if len(buttons) != 1 || buttons[0].Text != "Rules" || buttons[0].URL != "https://example.com/rules" {
			t.Fatalf("buttons = %v", buttons)
		}
	})

	t.Run("malformed button line is dropped, not erroring", func(t *testing.T) {
		text, buttons := parseTemplateArgs("Hello\nnot a button\nReal|https://ok.example")
		if text != "Hello" {
			t.Fatalf("text = %q", text)
		}
		if len(buttons) != 1 || buttons[0].Text != "Real" {
			t.Fatalf("buttons = %v, want only the well-formed one", buttons)
		}
	})

	t.Run("non-http(s) url is dropped", func(t *testing.T) {
		_, buttons := parseTemplateArgs("Hi\nEvil|javascript:alert(1)")
		if len(buttons) != 0 {
			t.Fatalf("buttons = %v, want the javascript: url rejected", buttons)
		}
	})

	t.Run("button count capped", func(t *testing.T) {
		args := "Hi"
		for range 20 {
			args += "\nBtn|https://example.com"
		}
		_, buttons := parseTemplateArgs(args)
		if len(buttons) > 8 {
			t.Fatalf("len(buttons) = %d, want capped at MaxTemplateButtons (8)", len(buttons))
		}
	})
}
