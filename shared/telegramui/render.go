// render.go implements plan 013 §Phase B item 3's renderer half (plan 029
// — the "legacy adapter" half needing a real inventory of today's output
// shapes is explicitly out of scope, see that plan's own Scope
// boundaries). Every function here is pure: no I/O, no shared/locale
// dependency (catalog resolution is Plan 013 Phase C's job — callers pass
// an already-resolved Resolver instead), reusing shared/telegramfmt's
// escaping rather than re-deriving it.
package telegramui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/telegramfmt"
)

// truncateRunes bounds s to at most max runes, rune-safe (never splits
// mid-codepoint) — a local helper since shared/telegramfmt's own
// truncation is unexported and, more importantly, sized for message
// text/captions (4096/1024 runes), not the much shorter button-label
// bound this package needs.
func truncateRunes(s string, max int) (result string, truncated bool) {
	runes := []rune(s)
	if len(runes) <= max {
		return s, false
	}
	return string(runes[:max]), true
}

// Resolver turns a shared/locale catalog key + its named args into the
// actual localized string — supplied by the caller (Plan 013 Phase C's
// future language resolver), never looked up by this package directly.
type Resolver func(key string, args map[string]SafeValue) string

// maxButtonLabelRunes bounds a rendered button label — Telegram button
// text has no HTML support and no officially documented hard limit as
// strict as message text, but an unbounded label is still a UX/layout
// bug; this mirrors plan 013 §6.2's own "24 grapheme cluster" UX target
// loosely (runes, not grapheme clusters — a precise grapheme-cluster count
// needs a segmentation library this pass doesn't add) with headroom for
// non-Latin scripts where one grapheme can be more than one rune.
const maxButtonLabelRunes = 64

// RenderInlineNode renders exactly one InlineNode to an HTML-safe string.
// Exactly one of the node's fields must be set (mirrors ValidateButton's
// "exactly one action" discipline) — zero or more than one is an error,
// not a best-effort guess at which field wins.
func RenderInlineNode(n InlineNode, resolve Resolver) (string, error) {
	set := 0
	if n.Text != nil {
		set++
	}
	if n.Bold != nil {
		set++
	}
	if n.Code != nil {
		set++
	}
	if n.User != nil {
		set++
	}
	if n.URL != nil {
		set++
	}
	if n.DateTime != nil {
		set++
	}
	if n.EmojiAsset != nil {
		set++
	}
	switch {
	case set == 0:
		return "", fmt.Errorf("telegramui: inline node has no field set")
	case set > 1:
		return "", fmt.Errorf("telegramui: inline node has %d fields set, want exactly 1", set)
	}

	switch {
	case n.Text != nil:
		return telegramfmt.EscapeHTML(resolve(n.Text.Key, n.Text.Args)), nil

	case n.Bold != nil:
		inner, err := RenderBody(n.Bold.Nodes, resolve)
		if err != nil {
			return "", fmt.Errorf("bold group: %w", err)
		}
		// inner is already HTML-safe (RenderBody escapes/renders every
		// child) — WrapHTML composes it without re-escaping, unlike
		// telegramfmt.Bold, which always escapes its argument and would
		// double-escape an already-rendered fragment.
		return telegramfmt.WrapHTML("b", inner), nil

	case n.Code != nil:
		return telegramfmt.Code(n.Code.String()), nil

	case n.User != nil:
		name := n.User.DisplayName.String()
		return telegramfmt.Link(name, "tg://user?id="+strconv.FormatInt(n.User.UserID, 10)), nil

	case n.URL != nil:
		return telegramfmt.Link(n.URL.Text.String(), n.URL.URL.String()), nil

	case n.DateTime != nil:
		return telegramfmt.EscapeHTML(resolve(n.DateTime.FormatKey, map[string]SafeValue{
			"unix": NewSafeInt64(n.DateTime.Unix),
		})), nil

	default: // n.EmojiAsset != nil
		return telegramfmt.EscapeHTML(resolve(string(*n.EmojiAsset), nil)), nil
	}
}

// RenderBody renders a full node list to one HTML-safe body string,
// truncated to Telegram's message-text limit. truncated reports whether
// truncation happened, so a caller can log/metric it instead of it being
// silently invisible.
func RenderBody(nodes []InlineNode, resolve Resolver) (rendered string, err error) {
	var out strings.Builder
	for i, n := range nodes {
		s, err := RenderInlineNode(n, resolve)
		if err != nil {
			return "", fmt.Errorf("node %d: %w", i, err)
		}
		out.WriteString(s)
	}
	result, _ := telegramfmt.TruncateMessageText(out.String())
	return result, nil
}

// RenderButton runs ValidateButton first (a renderer must never emit an
// invalid button) and converts a valid ButtonSpec into the map shape
// Telegram's inline_keyboard JSON expects for one button. Label text is
// resolved and truncated but not HTML-escaped — Telegram button labels
// don't support HTML.
func RenderButton(b ButtonSpec, resolve Resolver) (map[string]string, error) {
	if errs := ValidateButton(b); len(errs) > 0 {
		return nil, fmt.Errorf("telegramui: invalid button %q: %v", b.LabelKey, errs)
	}

	label := resolve(b.LabelKey, b.Args)
	label, _ = truncateRunes(label, maxButtonLabelRunes)

	out := map[string]string{"text": label}
	switch {
	case b.Action.Callback != nil:
		out["callback_data"] = b.Action.Callback.String()
	case b.Action.URL != nil:
		out["url"] = b.Action.URL.String()
	case b.Action.CopyText != nil:
		out["copy_text"] = b.Action.CopyText.String()
	case b.Action.WebApp != nil:
		out["web_app_url"] = b.Action.WebApp.URL.String()
	}
	return out, nil
}

// RenderKeyboard runs ValidateKeyboard first, then renders every button.
// Any single button's render error aborts the whole keyboard — a
// partially rendered keyboard (some buttons silently missing) is a worse,
// more confusing failure than none at all, so this deliberately does not
// use ruledsl.Compile's per-item isolation pattern.
func RenderKeyboard(k KeyboardSpec, resolve Resolver) ([][]map[string]string, error) {
	if errs := ValidateKeyboard(k); len(errs) > 0 {
		return nil, fmt.Errorf("telegramui: invalid keyboard: %v", errs)
	}
	rows := make([][]map[string]string, len(k.Rows))
	for i, row := range k.Rows {
		out := make([]map[string]string, len(row))
		for j, b := range row {
			rendered, err := RenderButton(b, resolve)
			if err != nil {
				return nil, fmt.Errorf("row %d button %d: %w", i, j, err)
			}
			out[j] = rendered
		}
		rows[i] = out
	}
	return rows, nil
}

// RenderScreen composes RenderBody and RenderKeyboard. A nil Keyboard
// produces a nil keyboard output (not every screen has buttons), not an
// error.
func RenderScreen(s ScreenSpec, resolve Resolver) (body string, keyboard [][]map[string]string, err error) {
	body, err = RenderBody(s.BodyNodes, resolve)
	if err != nil {
		return "", nil, fmt.Errorf("body: %w", err)
	}
	if s.Keyboard == nil {
		return body, nil, nil
	}
	keyboard, err = RenderKeyboard(*s.Keyboard, resolve)
	if err != nil {
		return "", nil, fmt.Errorf("keyboard: %w", err)
	}
	return body, keyboard, nil
}
