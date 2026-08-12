package telegramui

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/telegramfmt"
)

func plainResolver(t *testing.T) Resolver {
	t.Helper()
	return func(key string, args map[string]SafeValue) string {
		return key // identity resolver: the "resolved text" is just the key itself, for test simplicity
	}
}

func TestRenderInlineNode_Text(t *testing.T) {
	n := InlineNode{Text: &LocalizedText{Key: "hello <world>"}}
	got, err := RenderInlineNode(n, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "hello &lt;world&gt;" {
		t.Errorf("got %q, want escaped text", got)
	}
}

func TestRenderInlineNode_Code(t *testing.T) {
	c, err := NewSafeCode("x < y")
	if err != nil {
		t.Fatalf("NewSafeCode: %v", err)
	}
	n := InlineNode{Code: &c}
	got, err := RenderInlineNode(n, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := telegramfmt.Code("x < y")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRenderInlineNode_User(t *testing.T) {
	name, err := NewSafePlainText("Alice")
	if err != nil {
		t.Fatalf("NewSafePlainText: %v", err)
	}
	n := InlineNode{User: &UserRef{UserID: 12345, DisplayName: name, State: UserResolved}}
	got, err := RenderInlineNode(n, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, `href="tg://user?id=12345"`) {
		t.Errorf("got %q, want a tg://user?id=12345 link", got)
	}
	if !strings.Contains(got, "Alice") {
		t.Errorf("got %q, want the display name visible", got)
	}
}

func TestRenderInlineNode_URL(t *testing.T) {
	u, err := NewSafeURL("https://example.com")
	if err != nil {
		t.Fatalf("NewSafeURL: %v", err)
	}
	text, err := NewSafePlainText("click here")
	if err != nil {
		t.Fatalf("NewSafePlainText: %v", err)
	}
	n := InlineNode{URL: &SafeURLRef{URL: u, Text: text}}
	got, err := RenderInlineNode(n, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := telegramfmt.Link("click here", "https://example.com")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRenderInlineNode_DateTime(t *testing.T) {
	n := InlineNode{DateTime: &LocalizedDateTime{Unix: 1700000000, FormatKey: "date.short"}}
	got, err := RenderInlineNode(n, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "date.short" { // plainResolver echoes the key
		t.Errorf("got %q, want the resolver's output for the format key", got)
	}
}

func TestRenderInlineNode_EmojiAsset(t *testing.T) {
	name := LogicalEmojiName("fire")
	n := InlineNode{EmojiAsset: &name}
	got, err := RenderInlineNode(n, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "fire" {
		t.Errorf("got %q, want the resolver's output for the emoji name", got)
	}
}

func TestRenderInlineNode_NoFieldSetIsError(t *testing.T) {
	if _, err := RenderInlineNode(InlineNode{}, plainResolver(t)); err == nil {
		t.Fatal("expected an error for an empty InlineNode")
	}
}

func TestRenderInlineNode_MultipleFieldsSetIsError(t *testing.T) {
	c, _ := NewSafeCode("x")
	n := InlineNode{
		Text: &LocalizedText{Key: "a"},
		Code: &c,
	}
	if _, err := RenderInlineNode(n, plainResolver(t)); err == nil {
		t.Fatal("expected an error for an InlineNode with two fields set")
	}
}

// TestRenderInlineNode_NestedBoldDoesNotDoubleEscape is the specific
// regression this plan's own STOP condition anticipated: Bold's inner
// content (a rendered Link, already containing real <a> tags) must not be
// re-escaped when composed via WrapHTML.
func TestRenderInlineNode_NestedBoldDoesNotDoubleEscape(t *testing.T) {
	u, _ := NewSafeURL("https://example.com")
	text, _ := NewSafePlainText("click")
	linkNode := InlineNode{URL: &SafeURLRef{URL: u, Text: text}}

	boldNode := InlineNode{Bold: &InlineGroup{Nodes: []InlineNode{linkNode}}}
	got, err := RenderInlineNode(boldNode, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(got, "&lt;a") {
		t.Fatalf("got %q, the inner <a> tag was double-escaped", got)
	}
	if !strings.Contains(got, `<a href="https://example.com">click</a>`) {
		t.Fatalf("got %q, want a real, unescaped <a> tag inside <b>", got)
	}
	if !strings.HasPrefix(got, "<b>") || !strings.HasSuffix(got, "</b>") {
		t.Fatalf("got %q, want it wrapped in <b>...</b>", got)
	}
}

func TestRenderBody_ConcatenatesNodes(t *testing.T) {
	nodes := []InlineNode{
		{Text: &LocalizedText{Key: "hello "}},
		{Text: &LocalizedText{Key: "world"}},
	}
	got, err := RenderBody(nodes, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "hello world" {
		t.Errorf("got %q, want \"hello world\"", got)
	}
}

func TestRenderBody_ErrorPropagates(t *testing.T) {
	nodes := []InlineNode{{}} // invalid: no field set
	if _, err := RenderBody(nodes, plainResolver(t)); err == nil {
		t.Fatal("expected an error to propagate from an invalid node")
	}
}

func TestRenderBody_TruncatesAtMessageTextLimit(t *testing.T) {
	long := strings.Repeat("a", telegramfmt.MaxMessageTextRunes+100)
	nodes := []InlineNode{{Text: &LocalizedText{Key: long}}}
	resolver := func(key string, args map[string]SafeValue) string { return key }

	got, err := RenderBody(nodes, resolver)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len([]rune(got)) != telegramfmt.MaxMessageTextRunes {
		t.Errorf("got %d runes, want exactly MaxMessageTextRunes (%d)", len([]rune(got)), telegramfmt.MaxMessageTextRunes)
	}
}

func TestRenderButton_CallbackAction(t *testing.T) {
	cb, err := NewCallbackRef("pnl:home")
	if err != nil {
		t.Fatalf("NewCallbackRef: %v", err)
	}
	b := ButtonSpec{LabelKey: "panel.home", Intent: IntentPrimary, Action: ButtonAction{Callback: &cb}}
	got, err := RenderButton(b, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got["text"] != "panel.home" {
		t.Errorf("text = %q, want %q", got["text"], "panel.home")
	}
	if got["callback_data"] != "pnl:home" {
		t.Errorf("callback_data = %q, want %q", got["callback_data"], "pnl:home")
	}
}

func TestRenderButton_URLAction(t *testing.T) {
	u, _ := NewSafeURL("https://example.com")
	b := ButtonSpec{LabelKey: "open.site", Intent: IntentNeutral, Action: ButtonAction{URL: &u}}
	got, err := RenderButton(b, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got["url"] != "https://example.com" {
		t.Errorf("url = %q, want %q", got["url"], "https://example.com")
	}
}

func TestRenderButton_CopyTextAction(t *testing.T) {
	ct, _ := NewSafeCopyText("copy-me")
	b := ButtonSpec{LabelKey: "copy.btn", Intent: IntentNeutral, Action: ButtonAction{CopyText: &ct}}
	got, err := RenderButton(b, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got["copy_text"] != "copy-me" {
		t.Errorf("copy_text = %q, want %q", got["copy_text"], "copy-me")
	}
}

func TestRenderButton_WebAppAction(t *testing.T) {
	u, _ := NewSafeURL("https://example.com/app")
	b := ButtonSpec{LabelKey: "open.app", Intent: IntentNeutral, Action: ButtonAction{WebApp: &SafeWebApp{URL: u}}}
	got, err := RenderButton(b, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got["web_app_url"] != "https://example.com/app" {
		t.Errorf("web_app_url = %q, want %q", got["web_app_url"], "https://example.com/app")
	}
}

func TestRenderButton_InvalidButtonIsRejected(t *testing.T) {
	// No action set at all — ValidateButton's own "no action" case.
	b := ButtonSpec{LabelKey: "broken"}
	if _, err := RenderButton(b, plainResolver(t)); err == nil {
		t.Fatal("expected an error for a button with no action")
	}
}

func TestRenderButton_LabelTruncated(t *testing.T) {
	cb, _ := NewCallbackRef("x")
	longLabel := strings.Repeat("a", maxButtonLabelRunes+10)
	b := ButtonSpec{LabelKey: "k", Intent: IntentPrimary, Action: ButtonAction{Callback: &cb}}
	resolver := func(key string, args map[string]SafeValue) string { return longLabel }

	got, err := RenderButton(b, resolver)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len([]rune(got["text"])) != maxButtonLabelRunes {
		t.Errorf("label = %d runes, want exactly %d", len([]rune(got["text"])), maxButtonLabelRunes)
	}
}

func TestRenderKeyboard_MultiRowOrder(t *testing.T) {
	cb1, _ := NewCallbackRef("a")
	cb2, _ := NewCallbackRef("b")
	cb3, _ := NewCallbackRef("c")
	kb := KeyboardSpec{Rows: [][]ButtonSpec{
		{{LabelKey: "row0col0", Intent: IntentPrimary, Action: ButtonAction{Callback: &cb1}}},
		{
			{LabelKey: "row1col0", Intent: IntentPrimary, Action: ButtonAction{Callback: &cb2}},
			{LabelKey: "row1col1", Intent: IntentPrimary, Action: ButtonAction{Callback: &cb3}},
		},
	}}
	got, err := RenderKeyboard(kb, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d rows, want 2", len(got))
	}
	if len(got[0]) != 1 || len(got[1]) != 2 {
		t.Fatalf("row shapes = %d, %d — want 1, 2", len(got[0]), len(got[1]))
	}
	if got[0][0]["text"] != "row0col0" || got[1][0]["text"] != "row1col0" || got[1][1]["text"] != "row1col1" {
		t.Errorf("button order not preserved: %+v", got)
	}
}

func TestRenderKeyboard_InvalidButtonAbortsWholeKeyboard(t *testing.T) {
	cb, _ := NewCallbackRef("ok")
	kb := KeyboardSpec{Rows: [][]ButtonSpec{
		{{LabelKey: "good", Intent: IntentPrimary, Action: ButtonAction{Callback: &cb}}},
		{{LabelKey: "bad"}}, // no action — invalid
	}}
	if _, err := RenderKeyboard(kb, plainResolver(t)); err == nil {
		t.Fatal("expected an error — one invalid button must abort the whole keyboard")
	}
}

func TestRenderScreen_NoKeyboard(t *testing.T) {
	s := ScreenSpec{TitleKey: "t", BodyNodes: []InlineNode{{Text: &LocalizedText{Key: "hi"}}}}
	body, kb, err := RenderScreen(s, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if body != "hi" {
		t.Errorf("body = %q, want %q", body, "hi")
	}
	if kb != nil {
		t.Errorf("keyboard = %+v, want nil", kb)
	}
}

func TestRenderScreen_WithKeyboard(t *testing.T) {
	cb, _ := NewCallbackRef("x")
	s := ScreenSpec{
		TitleKey:  "t",
		BodyNodes: []InlineNode{{Text: &LocalizedText{Key: "hi"}}},
		Keyboard: &KeyboardSpec{Rows: [][]ButtonSpec{
			{{LabelKey: "btn", Intent: IntentPrimary, Action: ButtonAction{Callback: &cb}}},
		}},
	}
	body, kb, err := RenderScreen(s, plainResolver(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if body != "hi" {
		t.Errorf("body = %q, want %q", body, "hi")
	}
	if len(kb) != 1 || len(kb[0]) != 1 || kb[0][0]["text"] != "btn" {
		t.Errorf("keyboard = %+v, want one row with one \"btn\" button", kb)
	}
}

func TestRenderScreen_BodyErrorPropagates(t *testing.T) {
	s := ScreenSpec{BodyNodes: []InlineNode{{}}} // invalid
	if _, _, err := RenderScreen(s, plainResolver(t)); err == nil {
		t.Fatal("expected a body render error to propagate")
	}
}

func TestRenderScreen_KeyboardErrorPropagates(t *testing.T) {
	s := ScreenSpec{
		BodyNodes: []InlineNode{{Text: &LocalizedText{Key: "hi"}}},
		Keyboard:  &KeyboardSpec{Rows: [][]ButtonSpec{{{LabelKey: "bad"}}}}, // invalid: no action
	}
	if _, _, err := RenderScreen(s, plainResolver(t)); err == nil {
		t.Fatal("expected a keyboard render error to propagate")
	}
}
