package dispatcher

import (
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func parseCommand(text string) (cmd, args string) {
	text = strings.TrimSpace(text)
	if len(text) == 0 {
		return "", ""
	}

	// Must start with prefix OR be a Persian word command
	first := rune(text[0])
	hasBotPrefix := first == '/' || first == '!' || first == '.'
	if hasBotPrefix {
		text = text[1:]
	}

	parts := strings.SplitN(text, " ", 2)
	cmd = strings.ToLower(parts[0])

	// Strip @botname suffix: "ban@mybot" → "ban"
	if at := strings.IndexByte(cmd, '@'); at != -1 {
		cmd = cmd[:at]
	}

	if len(parts) > 1 {
		args = strings.TrimSpace(parts[1])
	}

	// Persian commands don't need prefix — match directly
	if !hasBotPrefix {
		if _, ok := commands.Resolve(cmd); !ok {
			// Not a known command → not a command at all
			return "", ""
		}
	}

	return cmd, args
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
