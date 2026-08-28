package cmdhandler

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// modConfirmText.go holds the two small pieces of a moderation command that
// depend on its arguments rather than on its action alone.

// telegramCustomTitleMaxRunes is Telegram's documented cap on
// setChatAdministratorCustomTitle. Enforced here so an over-long title is
// trimmed to something usable instead of being rejected outright by the
// Bot API, which would leave a promoted admin with no title and an error
// in the log.
const telegramCustomTitleMaxRunes = 16

// promoteTitleFromArgs reads the custom admin title out of a promote
// command's arguments: «ارتقا پشمک شمشیری» in reply to someone, or
// «ارتقا @user پشمک شمشیری» with the target named inline.
func promoteTitleFromArgs(event models.CommandEvent) string {
	args := strings.TrimSpace(event.Args)
	if args == "" {
		return ""
	}
	// With a reply, the target is the replied-to message and every argument
	// word is title. Without one, the first token named the target and only
	// what follows is title.
	title := args
	if event.TargetID == 0 {
		title = strings.TrimSpace(splitCommandArgs(args).Duration)
	}
	if title == "" {
		return ""
	}
	if r := []rune(title); len(r) > telegramCustomTitleMaxRunes {
		title = strings.TrimSpace(string(r[:telegramCustomTitleMaxRunes]))
	}
	return title
}

// PromoteTitleFromArgs is the exported test/external-use wrapper around
// promoteTitleFromArgs — same shape as permissions.go's
// SplitArgsRemainder/ParseDuration/RequiredPermission, named for
// shared/commandengine/executor's own Deps.TitleFromArgs field, which
// engineDeps() (commandengine.go) binds directly to the unexported
// promoteTitleFromArgs in production (no need for this wrapper there,
// same package); tests/unit/commandengine lives outside this package and
// needs this to exercise the REAL, unmodified title-computation logic
// rather than a fake standing in for it.
func PromoteTitleFromArgs(event models.CommandEvent) string {
	return promoteTitleFromArgs(event)
}

// modActionConfirmText renders the user-facing confirmation for a
// moderation action, or "" when that action has none. Returned to the
// caller to attach to the ActionRequest itself rather than published
// separately, so the message can never precede the action it describes.
func (h *Handler) modActionConfirmText(ctx context.Context, event models.CommandEvent, action models.ActionType, targetID int64, duration int) string {
	key, ok := modActionConfirmKey[action]
	if !ok {
		return ""
	}
	lang := h.langFor(ctx, event.ChatID)
	switch {
	case action == models.ActionLockGroup || action == models.ActionReopenGroup:
		// Group-scoped — no target user to mention.
		return locale.T(lang, key)
	case action == models.ActionBan && duration > 0:
		// Found 2026-08-18 live: "ban 2h" executed a real temporary ban
		// (action-worker already honors Duration via until_date) but this
		// confirmation unconditionally claimed "برای همیشه" (permanent)
		// regardless of the actual duration.
		return locale.T(lang, "cmd.mod_ban_done_temp", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)), humanDuration(lang, duration))
	case action == models.ActionMute && duration > 0:
		// Same gap as ban's own temp case above, found 2026-08-28 while
		// matching a user-supplied reference style that explicitly shows
		// the mute duration ("به مدت [ 3 ساعت ] سکوت شد") — cmd.mod_mute_done
		// never mentioned duration at all, even for an explicit "سکوت 2
		// ساعت".
		return locale.T(lang, "cmd.mod_mute_done_temp", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)), humanDuration(lang, duration))
	}
	// Every per-user confirmation template takes (id, display name) — see
	// userLabel for why the id is the fallback.
	return locale.T(lang, key, locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)))
}
