package dispatcher

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/mrjvadi/antispamV2/shared/commands"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func parseCommand(text string) (cmd, args string) {
	return parseCommandForLanguages(text, "en", "fa")
}

func parseCommandForLanguages(text string, languages ...string) (cmd, args string) {
	text = strings.TrimSpace(text)
	if len(text) == 0 {
		return "", ""
	}

	// Must start with prefix OR be a Persian word command
	first := rune(text[0])
	hasBotPrefix := first == '/' || first == '!' || first == '.'

	if hasBotPrefix {
		text = strings.TrimSpace(text[1:])
		if text == "" {
			return "", ""
		}

		// Strip Telegram's optional @botname suffix from the first token,
		// then try the same longest-phrase resolver as plain Persian text.
		// Telegram only marks the first token as a bot_command entity, but
		// users routinely type localized phrases such as "/قفل گروه"; the
		// parser should accept what the trigger catalog explicitly promises.
		firstEnd := strings.IndexFunc(text, unicode.IsSpace)
		if firstEnd < 0 {
			firstEnd = len(text)
		}
		firstToken := text[:firstEnd]
		if at := strings.IndexByte(firstToken, '@'); at != -1 {
			firstToken = firstToken[:at]
		}
		withoutMention := firstToken + text[firstEnd:]
		if id, rest, ok := commands.ResolveTextForLanguages(withoutMention, languages...); ok {
			return string(id), rest
		}

		// An unresolved single word may still be a per-group custom alias;
		// routeMessage resolves that layer with Redis after this pure parser.
		return strings.ToLower(firstToken), strings.TrimSpace(text[firstEnd:])
	}

	// Persian commands don't need a prefix, and their trigger word can be
	// more than one word (e.g. "قفل گروه", "پاک کردن اخطارها" — see
	// commands.ResolveText's own doc comment for why this can't just take
	// the first word). Longest-prefix resolution also lets "قفل هشتگ" win
	// over the shorter, valid "قفل" trigger.
	if id, rest, ok := commands.ResolveTextForLanguages(text, languages...); ok {
		return string(id), rest
	}

	// Not a known command → not a command at all
	return "", ""
}

// splitFirstToken splits text into its first whitespace-delimited token and
// the trimmed remainder — the same tokenization parseCommandForLanguages'
// own prefixed branch already uses inline for its "single unresolved word
// may be a per-group custom alias" fallback, factored out so routeText can
// reuse it for the unprefixed case too (see isCommandCandidate's doc
// comment on why that case needs its own path).
func splitFirstToken(text string) (first, rest string) {
	end := strings.IndexFunc(text, unicode.IsSpace)
	if end < 0 {
		return text, ""
	}
	return text[:end], strings.TrimSpace(text[end:])
}

// isCommandCandidate is the allocation-light gate before fetching a group's
// settings just to learn its command language. Prefixed text may be a custom
// per-group alias; unprefixed text must match some global language catalog.
// The real, language-scoped decision still happens afterward.
//
// This deliberately does NOT know about unprefixed per-group custom aliases
// (/setcommandword's own word is always bare, no prefix) — routeText has a
// separate, narrower fallback for that case (a single Redis HGET against
// the raw first token, no settings fetch), so this gate's cost stays flat
// regardless of how many groups have custom words configured.
func isCommandCandidate(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	if text[0] == '/' || text[0] == '!' || text[0] == '.' {
		return true
	}
	_, _, ok := commands.ResolveText(text)
	return ok
}

// botLabelFromSubject extracts "bot1" from "telegram.updates.raw.bot1" —
// the bot label a raw update was published under, used as part of the
// ingestion-level dedup key.
func botLabelFromSubject(subject string) string {
	const prefix = "telegram.updates.raw."
	return strings.TrimPrefix(subject, prefix)
}

// resolveBotID extracts the numeric bot ID straight out of that label's
// configured token — every Telegram bot token is formatted "<bot_id>:
// <secret>", so no getMe call is needed. Used only where an event must be
// pinned to the exact bot that received the underlying update (plan 008
// §9.3's join-request captcha DM, which Telegram only allows from the
// specific bot the user's chat_join_request went to — any other bot in the
// fleet would be rejected as "can't message a user who hasn't started a
// conversation"). Returns 0 (unresolved) if the label has no configured
// token, which the caller must treat as "pin unavailable," never fabricate
// a fallback bot.
func resolveBotID(label string) int64 {
	token := sharedcfg.Env("BOT_TOKEN_"+strings.ToUpper(label), "")
	idStr, _, ok := strings.Cut(token, ":")
	if !ok {
		return 0
	}
	var id int64
	fmt.Sscanf(idStr, "%d", &id)
	return id
}

func toSharedEntities(raw []rawEntity) []models.MessageEntity {
	out := make([]models.MessageEntity, len(raw))
	for i, e := range raw {
		out[i] = models.MessageEntity{
			Type:   e.Type,
			Offset: e.Offset,
			Length: e.Length,
			URL:    e.URL,
		}
	}
	return out
}

// ParseCommand is the exported version of parseCommand for unit tests.
func ParseCommand(text string) (cmd, args string) { return parseCommand(text) }
