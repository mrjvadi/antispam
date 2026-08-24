package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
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

// probeKindPaths mirrors probeUpdate's own switch statement (ingress.go) —
// the dot-path to an update kind's group id, and whether that kind must
// bypass ingress ownership filtering (bot membership changes, per
// probeUpdate's own doc comment). Used by preflightUpdate below to extract
// the same information probeUpdate computes, in the same token pass,
// instead of allowIngress paying for a second full parse of the same bytes
// (found 2026-08-17 via a load-test CPU profile: probeUpdate cost ~7% of
// gateway's total CPU on its own, on top of preflightUpdate's own pass).
var probeKindPaths = map[string]struct {
	path   []string
	bypass bool
}{
	"my_chat_member":      {[]string{"chat", "id"}, true},
	"chat_member":         {[]string{"chat", "id"}, true},
	"chat_join_request":   {[]string{"chat", "id"}, true},
	"message":             {[]string{"chat", "id"}, false},
	"edited_message":      {[]string{"chat", "id"}, false},
	"channel_post":        {[]string{"chat", "id"}, false},
	"edited_channel_post": {[]string{"chat", "id"}, false},
	"callback_query":      {[]string{"message", "chat", "id"}, false},
}

// preflightUpdate runs the minimal structural checks on a raw webhook/poller
// body, and — in the same single pass — extracts the update's group id and
// ingress-bypass flag (probeOK reports whether extraction succeeded; false
// means "let it through", the same contract probeUpdate's own doc comment
// already states). It never returns a reason string derived from the input
// itself (only a fixed, generic error), so a caller's error response can
// never echo attacker-controlled content back in the HTTP response.
//
// This is a single streaming pass over body via json.Decoder.Token(), not
// json.Unmarshal — found via a load-test CPU profile (2026-08-17) that the
// original two-Unmarshal version (once into map[string]json.RawMessage for
// the kind check, once into `any` just to walk it for the depth/array
// budget) spent ~17% of total gateway CPU decoding into the generic `any`
// tree alone, on top of two full syntax-validation passes over the same
// bytes. Token()-based walking never allocates that map[string]any/[]any
// tree at all — it inspects the token stream directly — while enforcing the
// exact same depth/array-length budget and top-level-kind checks.
func preflightUpdate(body []byte) (groupID int64, bypass bool, probeOK bool, err error) {
	if !utf8.Valid(body) {
		return 0, false, false, errInvalidUTF8
	}

	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()

	tok, terr := dec.Token()
	if terr != nil {
		return 0, false, false, errNotJSONObject
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return 0, false, false, errNotJSONObject
	}

	hasUpdateID := false
	kinds := 0
	for dec.More() {
		keyTok, terr := dec.Token()
		if terr != nil {
			return 0, false, false, errNotJSONObject
		}
		key, ok := keyTok.(string)
		if !ok {
			return 0, false, false, errNotJSONObject
		}
		if key == "update_id" {
			hasUpdateID = true
		}
		if slices.Contains(recognizedUpdateKinds, key) {
			kinds++
		}

		spec, wantsExtract := probeKindPaths[key]
		var path []string
		if wantsExtract {
			path = spec.path
		}
		var extracted int64
		found, verr := walkPreflightValue(dec, 1, path, &extracted)
		if verr != nil {
			return 0, false, false, verr
		}
		if wantsExtract && found {
			groupID, bypass, probeOK = extracted, spec.bypass, true
		}
	}
	if _, terr := dec.Token(); terr != nil { // closing '}'
		return 0, false, false, errNotJSONObject
	}
	// Reject trailing data after the single top-level object — matches
	// json.Unmarshal's own "no extra data" contract.
	if _, terr := dec.Token(); terr != io.EOF {
		return 0, false, false, errNotJSONObject
	}

	if !hasUpdateID {
		return 0, false, false, errMissingUpdateID
	}
	if kinds != 1 {
		return 0, false, false, errWrongKindCount
	}
	return groupID, bypass, probeOK, nil
}

var (
	errInvalidUTF8     = fmt.Errorf("body is not valid UTF-8")
	errNotJSONObject   = fmt.Errorf("body is not a JSON object")
	errMissingUpdateID = fmt.Errorf("missing update_id")
	errWrongKindCount  = fmt.Errorf("expected exactly one recognized update kind")
	errBudgetExceeded  = fmt.Errorf("nesting/array budget exceeded")
)

// walkPreflightValue consumes exactly one JSON value (object, array, or
// scalar) from dec, enforcing maxPreflightDepth and maxPreflightArrayLen as
// it goes — the streaming equivalent of the old checkBudget, but walking
// the token stream directly instead of a pre-decoded map[string]any/[]any
// tree. depth mirrors checkBudget's own convention: an immediate child of
// the top-level object is depth 1.
//
// When path is non-empty, it additionally looks for a key matching path[0]
// while walking an object, recursing into it with path[1:] — every other
// key/subtree is still fully walked and budget-checked, just not inspected
// for its value. Once path is fully consumed at a JSON number, *out is set
// and found=true is returned. This is how preflightUpdate extracts a
// recognized update's group id in the same pass that already walks the
// body for the depth/array budget, rather than a second dedicated parse.
func walkPreflightValue(dec *json.Decoder, depth int, path []string, out *int64) (bool, error) {
	if depth > maxPreflightDepth {
		return false, errBudgetExceeded
	}
	tok, err := dec.Token()
	if err != nil {
		return false, errNotJSONObject
	}
	d, isDelim := tok.(json.Delim)
	if !isDelim {
		if len(path) == 0 {
			if n, ok := tok.(json.Number); ok {
				if v, err := n.Int64(); err == nil {
					*out = v
					return true, nil
				}
			}
		}
		return false, nil // scalar: string, number, bool, null
	}
	found := false
	switch d {
	case '{':
		for dec.More() {
			keyTok, err := dec.Token() // key
			if err != nil {
				return false, errNotJSONObject
			}
			var childPath []string
			if key, ok := keyTok.(string); ok && len(path) > 0 && key == path[0] {
				childPath = path[1:]
			}
			childFound, err := walkPreflightValue(dec, depth+1, childPath, out)
			if err != nil {
				return false, err
			}
			found = found || childFound
		}
		if _, err := dec.Token(); err != nil { // closing '}'
			return false, errNotJSONObject
		}
	case '[':
		count := 0
		for dec.More() {
			count++
			if count > maxPreflightArrayLen {
				return false, errBudgetExceeded
			}
			if _, err := walkPreflightValue(dec, depth+1, nil, out); err != nil {
				return false, err
			}
		}
		if _, err := dec.Token(); err != nil { // closing ']'
			return false, errNotJSONObject
		}
	}
	return found, nil
}
