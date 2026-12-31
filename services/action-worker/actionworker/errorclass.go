package actionworker

import (
	"errors"
	"fmt"
	"strings"
)

// ErrorClass is the 5-way Telegram error classification prog.md §9 asks
// for — Telegram doesn't expose structured error codes beyond
// error_code+description, so this matches on known description substrings
// (case-insensitive), the same technique most Telegram client libraries use.
// This is inherently heuristic, not a stable contract Telegram guarantees;
// the substring lists cover the common cases seen in production bots, not
// every possible description string.
type ErrorClass int

const (
	// ErrClassRetryable: transient/unknown failure — retry the same bot.
	ErrClassRetryable ErrorClass = iota
	// ErrClassRateLimited: 429 — pause the group, handled exactly as before.
	ErrClassRateLimited
	// ErrClassPermission: this bot lacks the Telegram right to do this — try
	// the next candidate bot, don't retry this one.
	ErrClassPermission
	// ErrClassPermanent: the action can never succeed regardless of which bot
	// tries (bad chat/message id, can't restrict an owner, etc.) — no
	// retry, no bot fallback.
	ErrClassPermanent
	// ErrClassAlreadyApplied: the desired end-state is already true (message
	// already gone, user already left/unbanned) — treat as success, not a
	// failure, so it doesn't pollute error metrics or retry.
	ErrClassAlreadyApplied
)

var alreadyAppliedSubstrings = []string{
	"message to delete not found",
	"message to edit not found",
	"user_not_participant",
	"user not found",
	"participant_id_invalid",
}

var permissionSubstrings = []string{
	"not enough rights",
	"have no rights",
	"chat_admin_required",
}

var permanentSubstrings = []string{
	"chat not found",
	"can't remove chat owner",
	"can't restrict chat owner",
	"user is an administrator of the chat",
	"message can't be deleted",
	"can't restrict self",
	"peer_id_invalid",
	"message_id_invalid",
	"chat_id_invalid",
}

// permanentActionError marks a deterministic producer/validation failure
// (invalid ban/mute duration, unknown action, unknown permission flag):
// retrying can never make it valid, so it is recorded as a permanent
// failure with audit/outcome/notification — never as a fake success
// (fix-COURT.md D-11, category 7).
type permanentActionError struct{ err error }

func (e *permanentActionError) Error() string { return e.err.Error() }
func (e *permanentActionError) Unwrap() error { return e.err }

func permanentErrorf(format string, args ...any) error {
	return &permanentActionError{err: fmt.Errorf(format, args...)}
}

func ClassifyTelegramError(err error) ErrorClass {
	var perm *permanentActionError
	if errors.As(err, &perm) {
		return ErrClassPermanent
	}
	tgErr, ok := err.(*telegramError)
	if !ok {
		return ErrClassRetryable
	}
	if tgErr.Code == 429 {
		return ErrClassRateLimited
	}

	desc := strings.ToLower(tgErr.Description)
	if containsAny(desc, alreadyAppliedSubstrings) {
		return ErrClassAlreadyApplied
	}
	if containsAny(desc, permanentSubstrings) {
		return ErrClassPermanent
	}
	if tgErr.Code == 403 || containsAny(desc, permissionSubstrings) {
		return ErrClassPermission
	}
	if tgErr.Code == 400 {
		// Unrecognized 400s: most are permanent parameter errors rather
		// than something a different bot or a retry could fix.
		return ErrClassPermanent
	}
	return ErrClassRetryable
}

// NewTelegramErrorForTest builds a Telegram API error for exercising
// ClassifyTelegramError from outside this package — telegramError itself
// stays unexported since nothing else needs to construct one in production.
func NewTelegramErrorForTest(code int, description string, retryAfter int) error {
	return &telegramError{Code: code, Description: description, RetryAfter: retryAfter}
}

func containsAny(s string, substrings []string) bool {
	for _, sub := range substrings {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
