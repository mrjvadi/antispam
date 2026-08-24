package cmdhandler

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// start.go is the private-chat onboarding flow (2026-08-21 user request):
// the first time someone opens a DM with the bot and sends /start, they
// pick a language from inline buttons, and only then get the welcome.
//
// Why a picker rather than Telegram's own language_code: language_code is
// the user's *app* language, which is frequently "en" for people who
// actually want Persian, and it cannot be corrected without changing
// Telegram itself. It is used only as the default highlight, never as the
// decision.
//
// The choice is stored per user (mongostore.SetUserLanguage), not per
// group: a private chat has no group, and the same admin may run groups in
// different languages.

// langCallbackPrefix must match dispatcher's own copy exactly (see
// services/dispatcher/dispatcher/callback.go). Same duplicated-constant
// arrangement as helpCallbackPrefix, for the same reason: the two services
// share no package that either would naturally import.
const langCallbackPrefix = "lng:"

// startLanguages is the set offered by the picker — exactly the languages
// the catalog actually ships, so a button can never select a language that
// falls back to another one anyway.
var startLanguages = []struct {
	Code  locale.Lang
	Label string // endonym: shown identically in every language
}{
	{locale.Fa, "فارسی 🇮🇷"},
	{locale.En, "English 🇬🇧"},
}

// handleStartCommand answers /start in a private chat.
func (h *Handler) handleStartCommand(ctx context.Context, event models.CommandEvent) {
	if event.ChatID < 0 {
		// /start inside a group is Telegram's own group-join deep link and
		// means nothing here. Silently ignored, like any unknown command.
		return
	}

	// Which bot is being DMed. In a group, action-worker picks any bot that
	// is a member; a private chat has no group and no membership, so nothing
	// tells it which bot may speak — the request is simply dropped with no
	// error anywhere. Every other PV reply in this codebase pins BotID for
	// exactly this reason (see replyDM, handlePingCommand); /start shipped
	// 2026-08-21 without it, which is why it silently did nothing: the
	// dispatcher routed it and command-handler handled it, but no message
	// was ever sent.
	botID, hasBot := resolveBotIDFromLabel(event.BotLabel)
	if !hasBot {
		h.log.Warn("start: could not resolve the bot for this private chat — no reply sent",
			logger.String("bot_label", event.BotLabel), logger.Int64("user_id", event.UserID))
		return
	}

	lang, chosen := h.userLanguage(ctx, event.UserID)
	if chosen {
		// Returning user — straight to the welcome, no picker.
		h.sendStartWelcome(ctx, event.ChatID, botID, lang, event.FirstName, event.Username)
		return
	}

	if h.mongo != nil {
		if err := h.mongo.MarkUserSeen(ctx, event.UserID); err != nil {
			h.log.Warn("start: could not record first contact", logger.Error(err),
				logger.Int64("user_id", event.UserID))
		}
	}
	h.sendLanguagePicker(ctx, event.ChatID, botID, h.suggestedLang(event.LanguageCode))
}

// suggestedLang picks which language renders the picker's own prompt. The
// prompt has to be written in *some* language before the user has chosen
// one, so Telegram's client language_code is used for that single purpose —
// a reasonable guess for one message, and never persisted.
func (h *Handler) suggestedLang(languageCode string) locale.Lang {
	if strings.HasPrefix(strings.ToLower(languageCode), "fa") {
		return locale.Fa
	}
	if languageCode == "" {
		return locale.DefaultLang
	}
	return locale.En
}

// userLanguage reads a user's stored private-chat language. chosen is false
// when they have never picked one, which is what /start branches on.
//
// Fails open to the default language: an unreachable Mongo must not block
// onboarding, and the worst case is a welcome in the wrong language that
// the user can re-pick.
func (h *Handler) userLanguage(ctx context.Context, userID int64) (locale.Lang, bool) {
	if h.mongo == nil {
		return locale.DefaultLang, false
	}
	prefs, found, err := h.mongo.GetUserPrefs(ctx, userID)
	if err != nil {
		h.log.Warn("start: user prefs read failed", logger.Error(err), logger.Int64("user_id", userID))
		return locale.DefaultLang, false
	}
	if !found || prefs.Language == "" {
		return locale.DefaultLang, false
	}
	return locale.Lang(prefs.Language), true
}

// sendLanguagePicker posts the one-time language question.
func (h *Handler) sendLanguagePicker(ctx context.Context, chatID, botID int64, prompt locale.Lang) {
	var row []map[string]string
	for _, l := range startLanguages {
		row = append(row, map[string]string{
			"text":          l.Label,
			"callback_data": langCallbackPrefix + string(l.Code),
		})
	}
	markup, err := json.Marshal(map[string]any{"inline_keyboard": [][]map[string]string{row}})
	if err != nil {
		h.log.Error("start: language keyboard encode failed", logger.Error(err))
		return
	}
	req := models.ActionRequest{
		GroupID:     chatID,
		Action:      models.ActionSendMessage,
		Reason:      locale.T(prompt, "cmd.start_pick_language"),
		ReplyMarkup: string(markup),
		BotID:       botID,
	}
	h.publishBestEffort(ctx, req.ActionSubject(), req)
}

// handleLanguageCallback stores the pressed language and replaces the
// picker with the welcome, in that order — the stored choice is what every
// later private reply reads, so a failure to save must not be papered over
// by a welcome that looks like it worked.
func (h *Handler) handleLanguageCallback(ctx context.Context, event models.PanelCallbackEvent) {
	code := strings.TrimPrefix(event.Data, langCallbackPrefix)
	lang, ok := supportedStartLanguage(code)
	if !ok {
		h.answerCallback(ctx, event, "")
		return
	}

	if h.mongo != nil {
		if err := h.mongo.SetUserLanguage(ctx, event.UserID, string(lang)); err != nil {
			h.log.Error("start: could not save language choice", logger.Error(err),
				logger.Int64("user_id", event.UserID), logger.String("lang", string(lang)))
			h.answerCallback(ctx, event, locale.T(lang, "cmd.start_language_failed"))
			return
		}
	}

	h.answerCallback(ctx, event, "")
	// Edit the picker into the welcome rather than sending a second
	// message, so the DM doesn't open with a stale question above the
	// answer — same edit-in-place treatment every panel button gets.
	h.editStartWelcome(ctx, event, lang)
}

func supportedStartLanguage(code string) (locale.Lang, bool) {
	for _, l := range startLanguages {
		if string(l.Code) == code {
			return l.Code, true
		}
	}
	return "", false
}

// startWelcomeText renders the welcome, substituting this deployment's own
// details: who is being greeted, and the real add-to-group deep link for
// the bot they are actually talking to (never a hardcoded @username — this
// project runs several bots from one codebase).
func (h *Handler) startWelcomeText(ctx context.Context, lang locale.Lang, firstName, username string) string {
	name := strings.TrimSpace(firstName)
	if name == "" {
		name = strings.TrimSpace(username)
	}
	if name == "" {
		name = locale.T(lang, "cmd.start_default_name")
	}

	addLink := "https://t.me/"
	if botUser := h.botUsername(ctx); botUser != "" {
		addLink += botUser + "?startgroup=new"
	} else {
		// No username resolved (getMe failed, or a token with no username).
		// Telegram's generic "add bot to group" flow still works from the
		// bot's own profile, so the welcome degrades to naming the step
		// rather than shipping a broken link.
		addLink = ""
	}

	if addLink == "" {
		return locale.T(lang, "cmd.start_welcome_nolink", name)
	}
	return locale.T(lang, "cmd.start_welcome", name, addLink)
}

func (h *Handler) sendStartWelcome(ctx context.Context, chatID, botID int64, lang locale.Lang, firstName, username string) {
	req := models.ActionRequest{
		GroupID: chatID,
		Action:  models.ActionSendMessage,
		Reason:  h.startWelcomeText(ctx, lang, firstName, username),
		BotID:   botID,
	}
	h.publishBestEffort(ctx, req.ActionSubject(), req)
}

func (h *Handler) editStartWelcome(ctx context.Context, event models.PanelCallbackEvent, lang locale.Lang) {
	req := models.ActionRequest{
		GroupID:   event.ChatID,
		MessageID: event.MessageID,
		Action:    models.ActionEditMessage,
		Reason:    h.startWelcomeText(ctx, lang, event.FirstName, event.Username),
		BotID:     event.BotID,
	}
	h.publishBestEffort(ctx, req.ActionSubject(), req)
}

// answerCallback stops the button's loading spinner, optionally with a
// toast. Pinned to the bot that sent the message, since Telegram only
// accepts the answer from that bot.
func (h *Handler) answerCallback(ctx context.Context, event models.PanelCallbackEvent, toast string) {
	if event.CallbackQueryID == "" {
		return
	}
	req := models.ActionRequest{
		GroupID:         event.ChatID,
		Action:          models.ActionAnswerCallback,
		CallbackQueryID: event.CallbackQueryID,
		Reason:          toast,
		BotID:           event.BotID,
	}
	h.publishBestEffort(ctx, req.ActionSubject(), req)
}
