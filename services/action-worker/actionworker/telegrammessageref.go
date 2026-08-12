package actionworker

import (
	"fmt"
	"time"
)

// telegrammessageref.go implements plan 015 §8's TelegramMessageRef — the
// shared internal result shape every send path is meant to eventually
// return, so a caller can track/schedule cleanup for the exact message
// that was sent — as the first concrete step of Phase C ("send result
// parity"). Plan 015 Phase A (child plan 055) found that only ActionWarn
// captured its own sent message's id; ActionSendMessage/ActionSendPhoto
// discarded theirs entirely by calling the client's error-only send
// methods. This file's TelegramMessageRef, and the ActionSendMessage/
// ActionSendPhoto changes in worker.go that build one, close that gap for
// those two action types — ActionWarn already had its own message id via
// sendWarnMessage's existing (separate) auto-delete path, untouched here.
//
// execute() accepts an optional *TelegramMessageRef out-parameter (see its
// own doc comment) so the two send cases can report a ref without adding a
// second return value to every other action type's branch; the caller
// (the main dispatch loop) threads it through finish() into
// publishActionOutcome, which carries only the ref's MessageID onward as
// ActionOutcomeEvent.SentMessageID (plan 015 §8 item 4) — the one field
// that event didn't already have (SenderBotID/ChatID would duplicate
// GroupID/the audit log's own SelectedActionBot).

// TelegramMessageRef identifies one specific sent Telegram message — plan
// 015 §8's exact field list.
type TelegramMessageRef struct {
	ChatID      int64
	MessageID   int64
	SenderBotID int64
	// ThreadID is left 0 for both current callers (ActionSendMessage/
	// ActionSendPhoto neither read nor write a forum topic thread today —
	// see plan 017 Phase F's own note that message_thread_id parsing needs
	// live-dispatcher-hot-path work not yet done). Filled in once a sender
	// actually supports posting to a specific topic.
	ThreadID int64
	SentAt   time.Time
}

// errSendReturnedNoMessageID is plan 015 §8.1's "parse success با message
// ID صفر fail/unsupported شود" (item 3): Telegram reporting ok=true but a
// zero message_id is not a valid outcome to treat as success — either the
// response shape wasn't what was expected (an unsupported reply variant)
// or something is genuinely wrong. A caller must fail closed here, never
// silently proceed with a TelegramMessageRef that doesn't actually
// identify anything.
func errSendReturnedNoMessageID(method string) error {
	return fmt.Errorf("%s: telegram reported success but returned no message id", method)
}
