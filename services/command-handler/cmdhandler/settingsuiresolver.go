package cmdhandler

import (
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/telegramui"
)

// settingsuiresolver.go bridges shared/settingsui's typed ScreenSpec
// output to shared/locale's catalog — the first real telegramui.Resolver
// this codebase has ever needed (grep-confirmed before writing this: zero
// production callers of telegramui.RenderScreen/RenderBody/RenderKeyboard
// existed anywhere before this file).
//
// A real, previously-undiscovered architecture gap was found while
// building this bridge, not papered over: shared/locale.T expands
// {emoji:name} catalog placeholders into <tg-emoji> HTML tags — content
// meant to reach Telegram already-safe-to-send. But
// telegramui.RenderInlineNode's Text-node branch HTML-escapes whatever its
// Resolver returns (proven by render_test.go's own
// TestRenderInlineNode_Text, which escapes literal "<"/">" in a resolved
// string), and telegramui.RenderButton takes its Resolver's output
// completely raw with no escaping at all (button text has no markup
// support to escape). Neither behavior composes safely with T's own
// trusted-HTML output: using T for body text would double-escape any
// <tg-emoji> tag it produced; using T for button text would leak a raw
// HTML tag into a plain-text button label, exactly the failure
// locale.TPlain's own doc comment warns against.
//
// Resolved for this pilot pass by using ONLY locale.TPlain (which never
// emits HTML — {emoji:name} resolves to a plain fallback character
// instead) for both body and button text. This is a real, deliberate
// trade-off (no premium custom-emoji rendering inside Policy Editor
// screens yet), not an oversight — properly reconciling shared/locale's
// emoji-tag output with shared/telegramui's escape-on-render assumption
// is a genuinely separate design question belonging to Plan 013 Phase C's
// own "language resolver" scope, flagged here as a real follow-up rather
// than guessed at under this pilot's time budget.
//
// Named-args limitation: shared/locale.T/TPlain take positional
// fmt.Sprintf-style args (...any), while telegramui.LocalizedText/
// ButtonSpec.Args carry a map[string]SafeValue (named args) — a map has no
// defined iteration order, so there is no generally-correct way to turn an
// arbitrary named-args map into a positional slice. Every catalog key this
// pilot pass actually uses has at most ONE arg (see the locale entries
// this same change adds), so this resolver only supports 0 or 1 args —
// deliberately not solved more generally here; a multi-arg named-template
// scheme (e.g. "{count}" placeholders instead of "%d") is, again, Plan 013
// Phase C/D's own future catalog-evolution work.
func policyEditorResolver(lang locale.Lang) telegramui.Resolver {
	return func(key string, args map[string]telegramui.SafeValue) string {
		if len(args) == 0 {
			return locale.TPlain(lang, key)
		}
		for _, v := range args {
			return locale.TPlain(lang, key, safeValueToAny(v))
		}
		return locale.TPlain(lang, key)
	}
}

// safeValueToAny extracts a telegramui.SafeValue's underlying raw value
// for use as a locale.TPlain positional arg — every concrete Safe* type in
// shared/telegramui exposes a public accessor (String()/Int64()) precisely
// so a caller outside that package can still get the value out despite
// SafeValue's own safeValue() marker method being unexported.
func safeValueToAny(v telegramui.SafeValue) any {
	switch sv := v.(type) {
	case telegramui.SafeInt64:
		return sv.Int64()
	case telegramui.SafePlainText:
		return sv.String()
	case telegramui.SafeURL:
		return sv.String()
	case telegramui.SafeCopyText:
		return sv.String()
	case telegramui.SafeUsername:
		return sv.String()
	case telegramui.CallbackRef:
		return sv.String()
	case telegramui.SafeWebApp:
		return sv.URL.String()
	default:
		return ""
	}
}
