package cmdhandler

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/telegramfmt"
)

// publiccommands.go holds the commands any member may use, and the one
// switch that takes them away.
//
// 2026-08-22 user request: «پینگ» and «ربات» are for everyone, «اکو» is for
// admins, and when the group turns on «قفل دستورات عمومی» ordinary members
// lose the public ones. That lock (Settings.BlockPublicCommands) already
// existed and was already enforced — but only inside utility-market, for
// price/weather/rate/gold. Nothing in command-handler consulted it, so the
// commands living here were either admin-only or unconditionally public
// with no middle setting.
//
// Echo needs nothing here: it is registered with an admin permission, so
// handler.go's generic capability gate covers it before it ever reaches a
// handler.

// publicCommandAllowed reports whether a non-admin may run a public command
// in this chat right now.
//
// Fails OPEN on a settings read error: a Mongo hiccup should not silently
// strip a group of its public commands, and the failure mode of a stray
// /ping is trivial next to the failure mode of the bot appearing dead.
func (h *Handler) publicCommandAllowed(ctx context.Context, event models.CommandEvent) bool {
	if event.ChatID > 0 {
		// A private chat has no group policy to apply.
		return true
	}
	snap, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.log.Warn("public command: settings read failed — allowing",
			logger.Error(err), logger.Int64("group_id", event.ChatID))
		return true
	}
	if !snap.Settings.BlockPublicCommands {
		return true
	}
	// The lock is on: admins keep the commands, everyone else loses them.
	// An anonymous admin (event.IsAnonymousAdmin) is a group admin whose
	// real user id Telegram never reveals here — see checkCapability's own
	// doc comment (permissions.go) for the full rationale; same "must be a
	// group admin" tier, so it must not fall through to the IsAdmin lookup
	// below, which can only ever match a real member id.
	if event.IsAnonymousAdmin {
		return true
	}
	isAdmin, err := h.settings.IsAdmin(ctx, event.ChatID, event.UserID)
	if err != nil {
		h.log.Warn("public command: admin check failed — denying",
			logger.Error(err), logger.Int64("group_id", event.ChatID))
		return false
	}
	return isAdmin
}

// handleBotCommand answers «ربات» with a short status card: who this bot
// is, and whether it can actually do its job in this chat.
//
// Deliberately readable by any member — "is the bot alive and does it have
// the rights it needs" is a question the whole group has, and answering it
// costs nothing.
func (h *Handler) handleBotCommand(ctx context.Context, event models.CommandEvent) {
	if !h.publicCommandAllowed(ctx, event) {
		h.cleanupCommandMessage(ctx, event)
		return
	}
	lang := h.langFor(ctx, event.ChatID)

	// «ربات» answers in character (2026-08-23 user request): a throwaway
	// retort to whoever pokes it, but respectful to anyone carrying a
	// global title — those are the bot owner's own people, and the title is
	// exactly the signal for "address this person properly".
	//
	// The greeting is picked per invocation, so repeating the command does
	// not repeat the same line back.
	if title, hasTitle := h.globalTitle(ctx, event.UserID); hasTitle {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.bot_greet_titled", title))
		return
	}
	if h.isRootSuperAdmin(event.UserID) {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.bot_greet_titled",
			locale.TPlain(lang, "cmd.title_root_admin")))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, randomCasualGreetingKey()))
	return
}

// botCasualGreetings is how many "cmd.bot_casual_N" lines the catalog
// carries. Pinned by TestEveryCasualGreetingExists — a key that does not
// exist renders as its own name, so an off-by-one here would show a user
// the literal text "cmd.bot_casual_7".
const botCasualGreetings = 6

// randomCasualGreetingKey picks one of the throwaway retorts.
//
// math/rand, not crypto/rand: this chooses a joke, and an attacker
// predicting which one gains nothing.
func randomCasualGreetingKey() string {
	return fmt.Sprintf("cmd.bot_casual_%d", rand.IntN(botCasualGreetings)+1)
}

// handleBotStatusCommand is the status card «ربات» used to print — kept as
// its own command rather than deleted, since "does the bot have the rights
// it needs here" is a real question and the greeting above no longer
// answers it.
func (h *Handler) handleBotStatusCommand(ctx context.Context, event models.CommandEvent) {
	if !h.publicCommandAllowed(ctx, event) {
		h.cleanupCommandMessage(ctx, event)
		return
	}
	lang := h.langFor(ctx, event.ChatID)

	username := h.botUsername(ctx)
	if username == "" {
		username = locale.TPlain(lang, "cmd.bot_unknown_username")
	}

	status := locale.TPlain(lang, "cmd.bot_status_limited")
	if event.ChatID < 0 {
		if botID := h.selfBotID(event); botID != 0 {
			if info, err := h.getChatMemberInfo(ctx, event.ChatID, botID); err != nil {
				h.log.Warn("bot status: getChatMember failed",
					logger.Error(err), logger.Int64("group_id", event.ChatID), logger.Int64("bot_id", botID))
			} else if info.Status == "administrator" || info.Status == "creator" {
				status = locale.TPlain(lang, "cmd.bot_status_admin")
			}
		} else {
			h.log.Warn("bot status: could not resolve this bot's own id",
				logger.String("bot_label", event.BotLabel))
		}
	}

	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.bot_card",
		telegramfmt.EscapeHTML(username), status))
}

// selfBotID resolves which bot received this command, so «ربات» reports on
// the bot the user is actually talking to.
//
// Falls back to this service's own configured token when the event carries
// no label. Reporting on the wrong bot in a multi-bot group would be a
// small inaccuracy; reporting on bot id 0 is a guaranteed wrong answer,
// which is what shipped first.
func (h *Handler) selfBotID(event models.CommandEvent) int64 {
	if id, ok := resolveBotIDFromLabel(event.BotLabel); ok && id != 0 {
		return id
	}
	id, _ := resolveBotIDFromToken(h.botToken)
	return id
}

// handleEchoCommand repeats the admin's text back into the chat.
//
// Admin-gated through the command registry, not here — see this file's own
// doc comment. The text is HTML-escaped: it is arbitrary user input landing
// in an HTML-parsed message, so an unescaped '<' would either corrupt the
// message or let an admin inject markup into the bot's own voice.
func (h *Handler) handleEchoCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)

	text := strings.TrimSpace(event.Args)
	if text == "" && event.ReplyText != "" {
		// «اکو» in reply to a message repeats that message instead.
		text = strings.TrimSpace(event.ReplyText)
	}
	if text == "" {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.echo_usage"))
		return
	}

	req := models.ActionRequest{
		GroupID: event.ChatID,
		Action:  models.ActionSendMessage,
		Reason:  telegramfmt.EscapeHTML(text),
		// Echoing a reply threads the echo onto the message being echoed,
		// so it reads as a response to that message rather than a stray
		// line at the bottom of the chat (2026-08-22 user request).
		ReplyToMessageID: event.ReplyToID,
	}
	h.publishBestEffort(ctx, req.ActionSubject(), req)

	// The invocation goes immediately, not on the usual grace delay: echo
	// exists to make the bot say something in the admin's place, and leaving
	// "اکو ..." visible above the echo defeats the point.
	del := models.ActionRequest{
		GroupID: event.ChatID, UserID: event.UserID, AuthorID: event.UserID, MessageID: event.MessageID,
		Action: models.ActionDelete, Reason: "cmd:echo invocation cleanup",
		// Exact named service-delete producer, stamped at the source:
		// the echo invocation is the admin's own command message, and
		// without the stamp the final gate rejects it missing_producer.
		Producer: models.ProducerServiceCommandCleanup,
	}
	h.publishBestEffort(ctx, del.ActionSubject(), del)
}
