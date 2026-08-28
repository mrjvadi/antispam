package msganalyzer

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// profanityreveal.go closes a real gap found in this session: a message
// deleted for matching ProfanityRule vanished with zero admin-visible
// trace of what it actually said — no group notice at all (a plain
// ActionDelete gets none, see models.appendAutoNotice's own doc comment),
// and even if there had been one, printing the actual profanity into the
// same group the bot just cleaned it from would defeat the point of the
// lock (see command-handler/censor.go's identical reasoning for the
// review queue's own display).
//
// The fix: post one group-visible "message removed" notice carrying a
// button only an admin can use to see the real text, delivered as a
// Telegram answerCallbackQuery toast (command-handler's
// handleRevealCallback) — never an edit, since editing the notice itself
// would leak the text to everyone in the group, the exact leak the button
// exists to prevent. The text itself was already being captured before
// this file existed: archiveViolations (analyzer.go) has stored the full
// event.Text of every violating message in Mongo's message_archive
// collection since before this feature, via ArchiveMessage. What was
// missing was purely the read path (mongostore.GetArchivedMessageText)
// and this notice/button to reach it.

// revealCallbackPrefix identifies a profanity-notice "see what they
// actually said" button press — data format "rvl:<message_id>". Must
// match dispatcher's own copy exactly (services/dispatcher/dispatcher/
// callback.go's revealCallbackPrefix) and command-handler's own copy
// (services/command-handler/cmdhandler/profanityreveal.go's
// revealCallbackPrefix) — three independent Go modules, so this is a
// plain duplicated string constant, not an import, same convention this
// codebase already uses for helpCallbackPrefix/panelCallbackPrefix.
const revealCallbackPrefix = "rvl:"

// hasProfanityViolation reports whether any violation in a message's
// result set is a profanity match — independent of which violation was
// "worst" (models.BuildActionsFromViolations only ever acts on the single
// highest-severity one), since the button's purpose ("what did they
// actually say") is about the message as a whole, not specifically about
// whichever violation happened to drive the action.
func hasProfanityViolation(violations []models.Violation) bool {
	for _, v := range violations {
		if v.Type == models.ViolationProfanity {
			return true
		}
	}
	return false
}

// hasDeleteAction reports whether actions contains an ActionDelete for
// this exact message — buildProfanityRevealNotice only offers a reveal
// button when the flagged message was actually removed; a profanity match
// that, for whatever configured reason, didn't result in a delete has
// nothing for the notice to explain.
func hasDeleteAction(actions []models.ActionRequest, messageID int64) bool {
	for _, a := range actions {
		if a.Action == models.ActionDelete && a.MessageID == messageID {
			return true
		}
	}
	return false
}

// revealDisplayLabel mirrors models.displayLabel (unexported, and this is
// a separate Go module so it can't be imported) — the offender's own best
// available name for the notice's {mention}.
func revealDisplayLabel(event models.TextEvent) string {
	if n := strings.TrimSpace(event.FirstName); n != "" {
		return n
	}
	if u := strings.TrimSpace(event.Username); u != "" {
		return "@" + u
	}
	return strconv.FormatInt(event.UserID, 10)
}

// inlineKeyboardButton/inlineKeyboardMarkup are the minimal Telegram
// inline-keyboard JSON shape ActionRequest.ReplyMarkup expects (a raw
// `{"inline_keyboard":[[...]]}` string, passed through untouched by
// action-worker) — message-analyzer has never needed to build a keyboard
// before this, so there is no shared helper to reuse from this module.
type inlineKeyboardButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data"`
}

type inlineKeyboardMarkup struct {
	InlineKeyboard [][]inlineKeyboardButton `json:"inline_keyboard"`
}

// revealKeyboard builds the single-button keyboard for one profanity
// notice, referencing the flagged message by id — the group (and thus
// which message_archive row to look up) is implicit from the callback's
// own chat when command-handler receives it.
func revealKeyboard(lang locale.Lang, messageID int64) string {
	btn := inlineKeyboardButton{
		Text:         locale.TPlain(lang, "cmd.reveal_btn"),
		CallbackData: fmt.Sprintf("%s%d", revealCallbackPrefix, messageID),
	}
	b, _ := json.Marshal(inlineKeyboardMarkup{InlineKeyboard: [][]inlineKeyboardButton{{btn}}})
	return string(b)
}

// buildProfanityRevealNotice builds the group-visible deletion notice for
// a profanity hit, or reports ok=false when no notice should be sent.
// mongoEnabled gates the whole thing: with no Mongo, archiveViolations
// never captured the text in the first place, so a button promising to
// reveal it would just be a broken promise — see this file's own doc
// comment.
//
// Kept as a pure function (no I/O, no *Analyzer receiver) deliberately:
// handle() itself isn't unit-testable without a live NATS JetStream (see
// this package's own test files, none of which exercise handle()
// directly), so every genuinely new decision this feature makes belongs
// in a plain function tests can call directly — same split this codebase
// already uses for PartitionByConfidence.
func buildProfanityRevealNotice(lang locale.Lang, event models.TextEvent, violations []models.Violation, actions []models.ActionRequest, mongoEnabled bool) (models.ActionRequest, bool) {
	if !mongoEnabled || !hasProfanityViolation(violations) || !hasDeleteAction(actions, event.MessageID) {
		return models.ActionRequest{}, false
	}
	text := locale.T(lang, "auto.action_profanity_delete", locale.Mention(event.UserID, revealDisplayLabel(event)))
	return models.ActionRequest{
		GroupID:     event.ChatID,
		UserID:      event.UserID,
		Action:      models.ActionSendMessage,
		Reason:      text,
		ReplyMarkup: revealKeyboard(lang, event.MessageID),
		// This notice is its own independent moderation record, not one of
		// several rules' opinions about the same decision (aggregationKeyFor
		// has no MessageID to key a plain send on) — see
		// ActionRequest.SkipAggregation's own doc comment for the exact
		// coalescing bug this avoids.
		SkipAggregation: true,
	}, true
}
