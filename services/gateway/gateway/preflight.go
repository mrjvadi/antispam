package gateway

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// preflight.go implements plan 012 §12 Phase B item 4: the minimal
// structural admission check for a webhook/poller body before it is
// trusted enough to publish to NATS. This is deliberately shallow —
// "moderation Rule وارد gateway نشود" (no moderation logic belongs in the
// gateway) — it never inspects message text, entities, or anything a spam
// Rule would care about. It only asks: is this well-formed enough to be a
// single Telegram Update, and not a JSON bomb.

// recognizedUpdateKinds is Telegram's full documented set of optional
// top-level Update fields (https://core.telegram.org/bots/api#update) —
// deliberately the complete official set, not just the subset dispatcher
// currently parses, so this check stays correct as dispatcher gains support
// for more kinds later without needing to change in lockstep. A field
// outside this set present in the body is simply ignored by this check
// (never a rejection reason on its own) — Telegram may add new kinds before
// this list is updated, and rejecting on an unknown field would make this
// gateway a single point of breakage for every future Bot API addition.
var recognizedUpdateKinds = []string{
	"message", "edited_message", "channel_post", "edited_channel_post",
	"business_connection", "business_message", "edited_business_message", "deleted_business_messages",
	"message_reaction", "message_reaction_count",
	"inline_query", "chosen_inline_result",
	"callback_query", "shipping_query", "pre_checkout_query", "purchased_paid_media",
	"poll", "poll_answer",
	"my_chat_member", "chat_member", "chat_join_request",
	"chat_boost", "removed_chat_boost",
}

const (
	// maxPreflightDepth bounds JSON nesting depth — a defense against a
	// deeply-nested-array/object JSON bomb designed to exhaust stack or CPU
	// during decode, independent of the overall byte-size cap already
	// enforced on the body.
	maxPreflightDepth = 64
	// maxPreflightArrayLen bounds any single JSON array's element count —
	// a defense against a flat-but-huge array (e.g. entities) that would
	// still fit under the byte cap but cost disproportionate CPU downstream.
	maxPreflightArrayLen = 10_000
)

// preflightUpdate runs the minimal structural checks on a raw webhook/poller
// body. It never returns a reason string derived from the input itself
// (only a fixed, generic error), so a caller's error response can never
// echo attacker-controlled content back in the HTTP response.
func preflightUpdate(body []byte) error {
	if !utf8.Valid(body) {
		return errInvalidUTF8
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return errNotJSONObject
	}

	if _, ok := top["update_id"]; !ok {
		return errMissingUpdateID
	}

	kinds := 0
	for _, k := range recognizedUpdateKinds {
		if _, ok := top[k]; ok {
			kinds++
		}
	}
	if kinds != 1 {
		return errWrongKindCount
	}

	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return errNotJSONObject
	}
	if err := checkBudget(v, 0); err != nil {
		return err
	}

	return nil
}

var (
	errInvalidUTF8     = fmt.Errorf("body is not valid UTF-8")
	errNotJSONObject   = fmt.Errorf("body is not a JSON object")
	errMissingUpdateID = fmt.Errorf("missing update_id")
	errWrongKindCount  = fmt.Errorf("expected exactly one recognized update kind")
	errBudgetExceeded  = fmt.Errorf("nesting/array budget exceeded")
)

// checkBudget walks a decoded JSON value enforcing maxPreflightDepth and
// maxPreflightArrayLen. Bounded by the caller's already-capped body size,
// so this is a depth/width sanity check on top of that, not the only
// defense against a large payload.
func checkBudget(v any, depth int) error {
	if depth > maxPreflightDepth {
		return errBudgetExceeded
	}
	switch t := v.(type) {
	case map[string]any:
		for _, child := range t {
			if err := checkBudget(child, depth+1); err != nil {
				return err
			}
		}
	case []any:
		if len(t) > maxPreflightArrayLen {
			return errBudgetExceeded
		}
		for _, child := range t {
			if err := checkBudget(child, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}
