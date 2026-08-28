package cmdhandler

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// forwardlockmode.go answers a direct user request (2026-08-29): "وقتی قفل
// فوروارد رو میزنیم بتونیم نوعشو انتخاب کنیم" — a bare "قفل فوروارد" no
// longer toggles BlockForwarded straight to on the way every other lock's
// bare "قفل <name>" still does (locktext.go's handleLockNameCommand is
// otherwise completely unchanged — see wantsForwardLockModePicker's own
// doc comment, and TestWantsForwardLockModePicker_OnlyFwdLockOn in
// forwardlockmode_test.go, which checks every other real toggle key stays
// unaffected). Instead it publishes a standalone message with an inline
// keyboard offering the three named modes the user asked for, and only
// enables the lock — with the chosen groupsettings.Settings.ForwardLockMode
// — once an admin actually presses one.
//
// This is a genuinely different axis from lockmode.go's "قفل X
// اخطار/سکوت/مسدود" grammar: that picks what HAPPENS to the sender of an
// already-recognized violation (warn/mute/kick/ban instead of just
// deleting); this picks WHICH forwards even count as a violation in the
// first place (all of them, vs. only channel-origin, vs. only
// user-origin). The two are independent and compose normally — an admin
// can pick a mode here and still layer a warn/mute/ban action on top via
// "قفل فوروارد اخطار" afterward, unaffected by anything in this file.
//
// Closest real template in this codebase: profanityreveal.go, built the
// same day — one new isolated callback prefix, one new
// PanelCallbackEvent-routed handler, no changes to any neighboring
// pnl:/hlp:/lng:/rvl: branch either here or in dispatcher's own copy.

// forwardLockCallbackPrefix identifies this feature's own button presses
// ("fwl:<mode>", mode one of the four consts below). Must match
// dispatcher's own copy exactly (see
// services/dispatcher/dispatcher/callback.go's forwardLockCallbackPrefix) —
// a plain duplicated string constant across two independent Go modules,
// same convention as revealCallbackPrefix/helpCallbackPrefix/
// langCallbackPrefix. Deliberately NOT nested under panelCallbackPrefix
// ("pnl:..."): like rvl:, this button lives on its own standalone message,
// not inside an open /panel session, so it carries no panel
// route/section state to look up.
const forwardLockCallbackPrefix = "fwl:"

// The three literal modes the user asked for, plus a bail-out. These are
// both the callback_data suffix ("fwl:channel") and the exact value
// written to groupsettings.Settings.ForwardLockMode — see that field's own
// doc comment for what each one means to enforcement
// (rules.ForwardedRule.Evaluate).
const (
	forwardLockModeAll     = "all"
	forwardLockModeChannel = "channel"
	forwardLockModeUser    = "user"
	forwardLockModeCancel  = "cancel"
)

// forwardLockModeLabelKey maps a mode to the one locale key that is BOTH
// its button's text (via locale.TPlain) and its confirmation sentence's
// mode word (via locale.T) — the same word either way, so the confirmation
// always echoes back the exact label the admin pressed instead of a
// second, independently-worded catalog entry that could drift from it.
// Unrecognized/empty falls back to "all", matching ForwardLockMode's own
// "empty means all" default.
func forwardLockModeLabelKey(mode string) string {
	switch mode {
	case forwardLockModeChannel:
		return "cmd.forward_lock_mode_btn_channel"
	case forwardLockModeUser:
		return "cmd.forward_lock_mode_btn_user"
	default:
		return "cmd.forward_lock_mode_btn_all"
	}
}

// renderForwardLockModePicker builds "قفل فوروارد"'s own prompt: the
// user's own literal header text, one button per mode in the user's own
// literal order (all, channel, user), and a 4th Cancel button — this
// session's own judgment call, per the task's explicit "you may add a back
// option" allowance — so an admin who opens the picker by mistake, or
// changes their mind, can back out without silently turning the lock on.
func renderForwardLockModePicker(lang locale.Lang) (text, markup string) {
	text = locale.T(lang, "cmd.forward_lock_mode_prompt")
	rows := [][]inlineButton{
		{{Text: locale.TPlain(lang, forwardLockModeLabelKey(forwardLockModeAll)), CallbackData: forwardLockCallbackPrefix + forwardLockModeAll}},
		{{Text: locale.TPlain(lang, forwardLockModeLabelKey(forwardLockModeChannel)), CallbackData: forwardLockCallbackPrefix + forwardLockModeChannel}},
		{{Text: locale.TPlain(lang, forwardLockModeLabelKey(forwardLockModeUser)), CallbackData: forwardLockCallbackPrefix + forwardLockModeUser}},
		{{Text: locale.TPlain(lang, "cmd.forward_lock_mode_btn_cancel"), CallbackData: forwardLockCallbackPrefix + forwardLockModeCancel}},
	}
	markup = marshalKeyboard(rows)
	return text, markup
}

// wantsForwardLockModePicker reports whether a bare "قفل <name>"/"lock
// <name>" invocation (handleLockNameCommand's own call, locktext.go)
// should show the mode picker instead of performing its normal,
// unconditional on/off toggle. True only for the "fwd" toggle's own LOCK
// direction — "باز فوروارد" (unlocking) and every other lock's
// "قفل <name>" must reach handleLockNameCommand's existing behavior
// completely unchanged. See TestWantsForwardLockModePicker_OnlyFwdLockOn,
// which checks this against every real registered toggle key across every
// toggle table (lockToggles/textLockToggles/serviceLockToggles/
// ownerToggles/advToggles).
func wantsForwardLockModePicker(toggleKey string, locked bool) bool {
	return locked && toggleKey == "fwd"
}

// publishForwardLockModePicker sends the standalone picker message — a
// plain ActionSendMessage like any other lock confirmation
// (cmd.lock_name_on and friends), deliberately not InteractivePanel: this
// is a short-lived, self-contained prompt, not a /panel session with its
// own idle-timeout scheduler.
func (h *Handler) publishForwardLockModePicker(ctx context.Context, event models.CommandEvent, lang locale.Lang) {
	text, markup := renderForwardLockModePicker(lang)
	send := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text, ReplyMarkup: markup}
	h.publishBestEffort(ctx, send.ActionSubject(), send)
}

// forwardLockModeFromCallbackData parses "fwl:<mode>", rejecting anything
// but the four modes this feature ever generates — never trust
// callback_data beyond the exact shape this code itself produced, same
// discipline as dispatcher's own join-gate parsing.
func forwardLockModeFromCallbackData(data string) (mode string, ok bool) {
	mode = strings.TrimPrefix(data, forwardLockCallbackPrefix)
	switch mode {
	case forwardLockModeAll, forwardLockModeChannel, forwardLockModeUser, forwardLockModeCancel:
		return mode, true
	default:
		return "", false
	}
}

// clearedKeyboardMarkup is an explicit empty inline_keyboard, distinct
// from an omitted ReplyMarkup: telegramclient.editMessageText only sends
// the reply_markup param at all when it's non-empty, so leaving
// ReplyMarkup "" on an edit means "leave the current keyboard exactly as
// it is" — the picker's 4 buttons would otherwise sit there, live and
// unanswerable, under the confirmation/cancellation text. See
// panel_test.go's own `{"inline_keyboard":[]}` literal for the same
// convention already used to close /panel.
func clearedKeyboardMarkup() string {
	return marshalKeyboard([][]inlineButton{})
}

// handleForwardLockModeCallback answers a "fwl:<mode>" button press:
// Cancel edits the message to say so and leaves settings untouched; any of
// the three real modes both sets ForwardLockMode and turns BlockForwarded
// on — "قفل فوروارد" is "I want to lock forwards, and here's which kind,"
// not two separate steps.
//
// Re-checks PermConfig on every press — the same permission
// handleLockNameCommand's own command path requires (shared/commands'
// Lock spec) — since anyone in the group can physically press an inline
// button, not just an admin; same reasoning as handlePanelCallback/
// handleRevealCallback's own re-check.
func (h *Handler) handleForwardLockModeCallback(ctx context.Context, event models.PanelCallbackEvent) {
	lang := h.langFor(ctx, event.ChatID)

	allowed, err := h.checkCapability(ctx, event.ChatID, event.UserID, groupsettings.PermConfig)
	if err != nil || !allowed {
		h.answerPanelCallback(ctx, event, locale.TPlain(lang, "cmd.panel_no_permission"))
		return
	}

	mode, ok := forwardLockModeFromCallbackData(event.Data)
	if !ok {
		h.answerPanelCallback(ctx, event, "")
		return
	}

	if mode == forwardLockModeCancel {
		edit := panelEditAction(event, locale.T(lang, "cmd.forward_lock_mode_cancelled"), clearedKeyboardMarkup())
		h.publishBestEffort(ctx, edit.ActionSubject(), edit)
		h.answerPanelCallback(ctx, event, "")
		return
	}

	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		s.BlockForwarded = true
		s.ForwardLockMode = mode
	})
	if err != nil {
		h.log.Error("forward-lock-mode: settings update failed", logger.Error(err),
			logger.Int64("group_id", event.ChatID), logger.String("mode", mode))
		h.answerPanelCallback(ctx, event, "")
		return
	}

	lang = locale.Lang(after.Settings.Language)
	modeLabel := locale.T(lang, forwardLockModeLabelKey(mode))
	confirmText := locale.T(lang, "cmd.forward_lock_mode_set", modeLabel)
	edit := panelEditAction(event, confirmText, clearedKeyboardMarkup())
	h.publishBestEffort(ctx, edit.ActionSubject(), edit)
	h.answerPanelCallback(ctx, event, "")

	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "lock_forward_mode",
		Reason:   "fwd -> " + mode,
		Metadata: map[string]any{"mode": mode},
	})
}
