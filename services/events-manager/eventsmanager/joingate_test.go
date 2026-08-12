package eventsmanager

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// joingate_test.go covers plan 002: the join-gate subsystem's most
// stateful, previously-untested piece — the cross-service callback-data
// contract between joinGateMarkup (this package, captcha.go) and its parser
// in services/dispatcher/dispatcher/dispatcher.go's routeCallbackQuery.
// Those two live in different services and are only connected by a shared
// string format; nothing else enforces they agree.
//
// Drift note (2026-08-04): plan 002's own quoted dispatcher-side excerpt
// (`gate, targetIDStr, _ := strings.Cut(rest, ":")`) is stale — later work
// this session extended routeCallbackQuery to also parse a 3-part
// "jg:join_request:<group_id>:<user_id>" form for join-request prompts, so
// the live parser now does `strings.Split(rest, ":")` plus an Sscanf
// branch. That branch only applies to models.JoinGateJoinRequest, which
// joinGateMarkup is never called with (grep-verified: it's only called with
// JoinGateCaptcha and JoinGateForcedJoin, both services/events-manager/*.go
// call sites) — the two-part "jg:<gate>:<user_id>" contract this test
// covers is unchanged for those two gates. parseJoinGateCallback below
// replicates dispatcher's real current parsing exactly (Split + Sscanf, not
// the plan's original Cut) so this test proves the real contract, not a
// stale one.

type joinGateInlineKeyboard struct {
	InlineKeyboard [][]struct {
		Text         string `json:"text"`
		CallbackData string `json:"callback_data"`
	} `json:"inline_keyboard"`
}

func extractCallbackData(t *testing.T, markup string) string {
	t.Helper()
	var kb joinGateInlineKeyboard
	if err := json.Unmarshal([]byte(markup), &kb); err != nil {
		t.Fatalf("joinGateMarkup produced invalid JSON: %v", err)
	}
	if len(kb.InlineKeyboard) != 1 || len(kb.InlineKeyboard[0]) != 1 {
		t.Fatalf("unexpected keyboard shape: %+v", kb)
	}
	return kb.InlineKeyboard[0][0].CallbackData
}

// parseJoinGateCallback replicates dispatcher.routeCallbackQuery's real
// two-part parsing branch ("jg:<gate>:<user_id>[:<choice_token>]") exactly,
// including its use of fmt.Sscanf, so a divergence between the two services
// is caught here rather than only at runtime.
func parseJoinGateCallback(data string) (gate string, targetUserID int64, ok bool) {
	rest, ok := strings.CutPrefix(data, "jg:")
	if !ok {
		return "", 0, false
	}
	parts := strings.Split(rest, ":")
	if len(parts) > 0 {
		gate = parts[0]
	}
	if len(parts) >= 2 {
		fmt.Sscanf(parts[1], "%d", &targetUserID)
	}
	return gate, targetUserID, true
}

func TestJoinGateMarkup_RoundTripsWithDispatcherParser_Captcha(t *testing.T) {
	markup := joinGateMarkup(models.JoinGateCaptcha, 12345, "verify")
	data := extractCallbackData(t, markup)

	if data != "jg:captcha:12345" {
		t.Fatalf("callback_data = %q, want %q", data, "jg:captcha:12345")
	}

	gate, targetUserID, ok := parseJoinGateCallback(data)
	if !ok {
		t.Fatal("dispatcher-side parser did not recognize the jg: prefix")
	}
	if gate != models.JoinGateCaptcha {
		t.Errorf("gate = %q, want %q", gate, models.JoinGateCaptcha)
	}
	if targetUserID != 12345 {
		t.Errorf("targetUserID = %d, want 12345", targetUserID)
	}
}

func TestJoinGateMarkup_RoundTripsWithDispatcherParser_ForcedJoin(t *testing.T) {
	markup := joinGateMarkup(models.JoinGateForcedJoin, 98765, "joined")
	data := extractCallbackData(t, markup)

	if data != "jg:forced_join:98765" {
		t.Fatalf("callback_data = %q, want %q", data, "jg:forced_join:98765")
	}

	gate, targetUserID, ok := parseJoinGateCallback(data)
	if !ok {
		t.Fatal("dispatcher-side parser did not recognize the jg: prefix")
	}
	if gate != models.JoinGateForcedJoin {
		t.Errorf("gate = %q, want %q", gate, models.JoinGateForcedJoin)
	}
	if targetUserID != 98765 {
		t.Errorf("targetUserID = %d, want 98765", targetUserID)
	}
}

// TestJoinGateMarkup_NegativeUserID proves the format doesn't break (no
// panic, still splits into gate + id) for a negative id, even though real
// Telegram user ids are always positive.
func TestJoinGateMarkup_NegativeUserID(t *testing.T) {
	markup := joinGateMarkup(models.JoinGateCaptcha, -42, "verify")
	data := extractCallbackData(t, markup)

	gate, targetUserID, ok := parseJoinGateCallback(data)
	if !ok {
		t.Fatal("dispatcher-side parser did not recognize the jg: prefix")
	}
	if gate != models.JoinGateCaptcha {
		t.Errorf("gate = %q, want %q", gate, models.JoinGateCaptcha)
	}
	if targetUserID != -42 {
		t.Errorf("targetUserID = %d, want -42", targetUserID)
	}
}

func TestResolveForcedAddCount(t *testing.T) {
	cases := []struct {
		configured int
		want       int
	}{
		{0, 1},
		{-5, 1},
		{3, 3},
	}
	for _, tt := range cases {
		if got := resolveForcedAddCount(tt.configured); got != tt.want {
			t.Errorf("resolveForcedAddCount(%d) = %d, want %d", tt.configured, got, tt.want)
		}
	}
}
