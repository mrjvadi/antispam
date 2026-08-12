package locale

import "fmt"

// Premium (custom) emoji support — prog.md §53 keeps *text* in the catalog,
// but an emoji id is not localized text: the same id renders in every
// language, so it lives alongside the fallback in the emoji registry
// itself (EmojiEntry.PremiumID, shared/locale/lang/emoji.json /
// settings/emoji.json — see emoji_registry.go), not in a separate
// environment variable. One file for both halves of "what does {emoji:x}
// mean," distributed the same way as everything else in that registry
// (embedded baseline → LOCALE_LANG_DIR override → NATS KV).
//
// Telegram renders these as <tg-emoji emoji-id="...">fallback</tg-emoji>
// under parse_mode=HTML, which every send path in this project already uses
// (see action-worker's telegramclient.go).
//
// ⚠️ Entitlement: the Bot API only accepts custom_emoji entities (in text)
// or icon_custom_emoji_id (on a button, Bot API 9.4+) from bots that have
// purchased an additional username on Fragment, or whose owner has an
// active Telegram Premium subscription. A non-entitled bot's send is
// rejected outright, not silently downgraded. That is why PremiumID is
// opt-in and empty by default: with no id set for a name, every call
// returns the plain unicode fallback (Emoji()) or omits the field entirely
// (PremiumEmojiID's ok=false) — behavior is byte-identical to a registry
// with no premium ids at all.
//
// Buttons never use Emoji(): Telegram inline-keyboard labels are plain
// strings with no entity support, so a <tg-emoji> tag there would be shown
// to the user literally. Use Emoji() only in message bodies; use
// PremiumEmojiID for InlineKeyboardButton.icon_custom_emoji_id.

// Emoji returns fallback wrapped as a premium emoji when name has a
// PremiumID registered in the emoji registry, and the bare fallback
// otherwise. fallback must always be a real unicode emoji: Telegram shows
// it to clients that cannot render the custom one, and it is what
// non-entitled bots send.
func Emoji(name, fallback string) string {
	id, ok := emojiPremiumID(name)
	if !ok {
		return fallback
	}
	return fmt.Sprintf(`<tg-emoji emoji-id="%s">%s</tg-emoji>`, id, fallback)
}

// PremiumEmojiID returns the raw custom-emoji document id registered for
// name (EmojiEntry.PremiumID), for callers that need the id itself rather
// than an inline <tg-emoji> tag — namely InlineKeyboardButton's
// icon_custom_emoji_id (Bot API 9.4): a dedicated field on the button
// object, not text markup, so Emoji()'s tag-composing shape doesn't apply
// there. ok is false when name has no id registered — callers must then
// leave the field unset entirely rather than sending an empty string.
func PremiumEmojiID(name string) (id string, ok bool) {
	return emojiPremiumID(name)
}
