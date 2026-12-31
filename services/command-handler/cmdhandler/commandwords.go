package cmdhandler

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/safeobs"
)

// resetCommandWordArg lets an admin clear their group's custom trigger for
// a command, reverting it to only the global default(s) — checked in both
// languages, same shape parseOnOff uses for its on/off synonyms.
var resetCommandWordArgs = map[string]bool{
	"reset": true, "default": true, "پیش‌فرض": true, "حذف": true,
}

// handleSetCommandWordCommand implements /setcommandword <command> <word>
// (کلمه‌دستور): a group-specific alias on top of shared/commands' global
// JSON catalog, stored in Redis (shared/redisstore's GroupCommandTrigger
// methods) and read back by commands.ResolveForGroup at dispatcher's
// command-resolution edge. <command> is resolved via the global catalog
// only (commands.Resolve, never ResolveForGroup) — an admin always names
// the command by one of its existing global words/ID, never by a custom
// one, so renaming a command twice can't get confusing about which one is
// "the real name."
//
// Malformed input (missing args, unknown target command) is logged and
// silently dropped rather than replied to — same convention
// handleSettingsCommand already uses for its own parse errors.
func (h *Handler) handleSetCommandWordCommand(ctx context.Context, event models.CommandEvent) {
	fields := strings.Fields(event.Args)
	if len(fields) < 2 {
		h.log.Warn("setcommandword: expected \"<command> <word>\"", safeobs.SafeString("args", event.Args))
		return
	}
	targetRaw, newWord := fields[0], fields[1]

	id, ok := commands.Resolve(targetRaw)
	if !ok {
		h.log.Warn("setcommandword: unknown target command", logger.String("target", targetRaw))
		return
	}

	lang := locale.DefaultLang
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		lang = locale.Lang(snap.Settings.Language)
	}

	var confirm string
	if resetCommandWordArgs[strings.ToLower(newWord)] {
		if err := h.redis.DeleteGroupCommandTrigger(ctx, event.ChatID, string(id)); err != nil {
			h.log.Error("setcommandword: reset failed", logger.Error(err))
			return
		}
		confirm = locale.T(lang, "cmd.setcommandword_reset_confirm", string(id))
		if err := h.auditCommandWordChange(ctx, event, id, "", ""); err != nil {
			confirm = auditFailureText(lang)
		}
	} else {
		previous, err := h.redis.SetGroupCommandTrigger(ctx, event.ChatID, string(id), newWord)
		if err != nil {
			h.log.Error("setcommandword: set failed", logger.Error(err))
			return
		}
		confirm = locale.T(lang, "cmd.setcommandword_confirm", string(id), newWord)
		if err := h.auditCommandWordChange(ctx, event, id, previous, newWord); err != nil {
			confirm = auditFailureText(lang)
		}
	}

	confirmMsg := models.ActionRequest{
		GroupID: event.ChatID,
		Action:  models.ActionSendMessage,
		Reason:  confirm,
	}
	h.publishBestEffort(ctx, confirmMsg.ActionSubject(), confirmMsg)

	cleanup := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}

func (h *Handler) auditCommandWordChange(ctx context.Context, event models.CommandEvent, id commands.ID, oldWord, newWord string) error {
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		ActorID:  event.UserID,
		Action:   "command_word_change:" + string(id),
		Reason:   oldWord + " -> " + newWord,
		Metadata: map[string]any{"command_id": string(id), "old_word": oldWord, "new_word": newWord},
	}); err != nil {
		return err
	}
	return nil
}
