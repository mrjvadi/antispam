// Package eventguard implements plan 012 §12 Phase C item 4: structural
// validators for the event types that cross service boundaries over NATS
// (TextEvent, ChatActionEvent, MediaEvent, CommandEvent, ProfileScanEvent,
// ActionRequest). It composes shared/inputguard for field-content checks
// (UTF-8/length/control-character/bidi rules already live there — this
// package never reimplements them) and adds event-shape checks inputguard
// has no concept of: which fields are required for a given event type, and
// bounded array/count fields (e.g. Entities).
//
// Every Violation this package can produce is deterministic by
// construction: eventguard only ever inspects the event's own already-
// decoded fields, never external state (Mongo/Redis/network) — so a
// non-empty Violations slice always means "this event can never become
// valid, no matter how many times it's retried," never "something
// downstream is temporarily broken." That is exactly the distinction plan
// 012 §12 Phase C item 6 needs to route a deterministic violation to
// msg.Term() instead of msg.Nak() — a transient failure (e.g. a Mongo
// write error) happens elsewhere in a consumer's own handler, after this
// package has already said an event's shape is fine, and stays Nak-able as
// it is today.
//
// Foundation only, per this project's established discipline (see
// shared/inputguard, shared/pgstore/actionexecutions.go,
// services/message-analyzer/msganalyzer/normalizer): no production
// consumer calls into this package yet. Wiring it into dispatcher's route
// path (and, separately and at higher risk, into every downstream
// consumer's Ack/Nak/Term choice) is later work, tracked in
// plans/021-dispatcher-event-validation-poison-message-policy.md's Steps 5-6.
package eventguard

import (
	"github.com/mrjvadi/antispamV2/shared/inputguard"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// Violation is one structural reason an event was rejected.
type Violation struct {
	// Field is the offending field's name, snake_case, matching its JSON tag.
	Field string
	// Code is a short, stable machine-readable reason — "zero", "empty",
	// "too_many", or an inputguard RiskFlag/Violation code when the field
	// failed content validation.
	Code string
}

// maxEntities/maxArgsLen/maxReasonLen bound the array/count-shaped fields
// inputguard's per-field policies don't cover on their own (those validate
// one string at a time, not a slice's length).
const (
	maxEntities = 200 // a legitimate message can have many formatting entities; still bounded
)

func textContentViolations(field string, kind inputguard.FieldKind, raw string) []Violation {
	if raw == "" {
		return nil
	}
	_, violations := inputguard.ValidateText(kind, raw)
	if len(violations) == 0 {
		return nil
	}
	out := make([]Violation, len(violations))
	for i, v := range violations {
		out[i] = Violation{Field: field, Code: v.Code}
	}
	return out
}

// ValidateTextEvent checks the shape every text-bearing message-analyzer/
// command-handler consumer receives.
func ValidateTextEvent(e models.TextEvent) []Violation {
	var out []Violation
	if e.ChatID == 0 {
		out = append(out, Violation{"chat_id", "zero"})
	}
	if e.UserID == 0 {
		out = append(out, Violation{"user_id", "zero"})
	}
	if e.MessageID == 0 {
		out = append(out, Violation{"message_id", "zero"})
	}
	out = append(out, textContentViolations("text", inputguard.FieldMessageText, e.Text)...)
	out = append(out, textContentViolations("username", inputguard.FieldUsername, e.Username)...)
	if len(e.Entities) > maxEntities {
		out = append(out, Violation{"entities", "too_many"})
	}
	return out
}

// ValidateCommandEvent extends ValidateTextEvent with CommandEvent's own
// fields — TextEvent is embedded, so its own required fields still apply.
func ValidateCommandEvent(e models.CommandEvent) []Violation {
	out := ValidateTextEvent(e.TextEvent)
	if e.Command == "" {
		out = append(out, Violation{"command", "empty"})
	}
	out = append(out, textContentViolations("args", inputguard.FieldCommandArg, e.Args)...)
	out = append(out, textContentViolations("reply_text", inputguard.FieldMessageText, e.ReplyText)...)
	out = append(out, textContentViolations("reply_caption", inputguard.FieldMessageText, e.ReplyCaption)...)
	return out
}

// ValidateChatActionEvent checks joins/leaves/pins/promotions — the events
// plan 001's redelivery guard (IsDuplicateChatAction) also keys on.
func ValidateChatActionEvent(e models.ChatActionEvent) []Violation {
	var out []Violation
	if e.ChatID == 0 {
		out = append(out, Violation{"chat_id", "zero"})
	}
	if e.UserID == 0 {
		out = append(out, Violation{"user_id", "zero"})
	}
	if e.Action == "" {
		out = append(out, Violation{"action", "empty"})
	}
	return out
}

// ValidateMediaEvent checks non-text attachments routed to nsfw-scanner and
// friends.
func ValidateMediaEvent(e models.MediaEvent) []Violation {
	var out []Violation
	if e.ChatID == 0 {
		out = append(out, Violation{"chat_id", "zero"})
	}
	if e.UserID == 0 {
		out = append(out, Violation{"user_id", "zero"})
	}
	if e.FileID == "" {
		out = append(out, Violation{"file_id", "empty"})
	}
	if e.MediaType == "" {
		out = append(out, Violation{"media_type", "empty"})
	}
	return out
}

// ValidateProfileScanEvent checks the join-time profile snapshot
// sybil-detection and events-manager both consume.
func ValidateProfileScanEvent(e models.ProfileScanEvent) []Violation {
	var out []Violation
	if e.UserID == 0 {
		out = append(out, Violation{"user_id", "zero"})
	}
	out = append(out, textContentViolations("username", inputguard.FieldUsername, e.Username)...)
	out = append(out, textContentViolations("first_name", inputguard.FieldName, e.FirstName)...)
	out = append(out, textContentViolations("last_name", inputguard.FieldName, e.LastName)...)
	return out
}

// ValidateActionRequest checks the one event type that ends in a real
// Telegram side effect — action-worker's sole input. Deliberately the
// strictest validator here: a malformed ActionRequest doesn't just get
// mis-routed, it can ban/mute/delete against the wrong target.
func ValidateActionRequest(a models.ActionRequest) []Violation {
	var out []Violation
	if a.GroupID == 0 {
		out = append(out, Violation{"group_id", "zero"})
	}
	if a.UserID == 0 {
		out = append(out, Violation{"user_id", "zero"})
	}
	if a.Action == "" {
		out = append(out, Violation{"action", "empty"})
	}
	if a.Duration < 0 {
		out = append(out, Violation{"duration_seconds", "negative"})
	}
	out = append(out, textContentViolations("reason", inputguard.FieldReason, a.Reason)...)
	return out
}
