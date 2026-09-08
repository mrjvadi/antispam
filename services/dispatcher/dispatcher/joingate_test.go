package dispatcher

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// joingate_test.go covers plan 021 (Plan 012 Phase C child plan) Step 2's
// own flagged follow-up: routeCallbackQuery's jg: branch now rejects
// (drops, does not publish) a callback_data value with an unrecognized
// gate name or the wrong number of colon-separated parts for its gate,
// instead of silently parsing a truncated prefix of it. Only the
// happy-path round trip was covered before this file — these are the
// rejection paths.
//
// Package dispatcher (in-package, not dispatcher_test) since
// routeCallbackQuery is unexported — matches this project's own testing
// convention (tests/unit/dispatcher is for exported API only).

// noopDispatcher builds a *Dispatcher safe to call routeCallbackQuery on
// for these tests: redis and pub are both nil, so recordGroupMember
// (called before the jg: branch for non-private chats) no-ops immediately
// (see its own d.redis == nil || d.pub == nil guard); pub is never reached
// on a rejected callback either way, since rejection returns before
// Publish.
func noopDispatcher(t *testing.T) *Dispatcher {
	t.Helper()
	return &Dispatcher{log: logger.Nop()}
}

func joinGateCQ(data string) *rawCallbackQuery {
	return &rawCallbackQuery{
		ID:   "cq1",
		From: rawUser{ID: 111},
		Message: &rawMessage{
			MessageID: 42,
			Chat:      rawChat{ID: -100123, Type: "supergroup"},
			From:      &rawUser{ID: 999}, // the bot that owns this message
		},
		Data: data,
	}
}

func TestRouteCallbackQuery_JoinGate_UnrecognizedGateIsDropped(t *testing.T) {
	d := noopDispatcher(t)
	err := d.routeCallbackQuery(context.Background(), 1, joinGateCQ("jg:not_a_real_gate:123"))
	if err != nil {
		t.Fatalf("routeCallbackQuery returned an error, want nil (silently dropped): %v", err)
	}
	// d.pub is nil — if the rejected callback had reached Publish, this
	// test would have panicked on a nil-pointer dereference instead of
	// returning cleanly. Reaching this line at all is the proof.
}

func TestRouteCallbackQuery_JoinGate_JoinRequestWrongPartCount(t *testing.T) {
	d := noopDispatcher(t)

	cases := []string{
		"jg:join_request:123",           // 2 parts, wants 3
		"jg:join_request:123:456:extra", // 4 parts, wants 3
	}
	for _, data := range cases {
		t.Run(data, func(t *testing.T) {
			if err := d.routeCallbackQuery(context.Background(), 1, joinGateCQ(data)); err != nil {
				t.Fatalf("routeCallbackQuery returned an error, want nil (silently dropped): %v", err)
			}
		})
	}
}

func TestRouteCallbackQuery_JoinGate_CaptchaWrongPartCount(t *testing.T) {
	d := noopDispatcher(t)

	cases := []string{
		"jg:captcha",                   // 1 part, wants 2-3
		"jg:captcha:123:extra:toomany", // 4 parts, wants 2-3
	}
	for _, data := range cases {
		t.Run(data, func(t *testing.T) {
			if err := d.routeCallbackQuery(context.Background(), 1, joinGateCQ(data)); err != nil {
				t.Fatalf("routeCallbackQuery returned an error, want nil (silently dropped): %v", err)
			}
		})
	}
}

func TestRouteCallbackQuery_JoinGate_ValidShapesAreNotRejected(t *testing.T) {
	// Regression guard: the strict validation added alongside the rejection
	// paths above must not itself start rejecting the legitimate shapes.
	// pub is nil here deliberately — a valid callback reaches
	// d.pub.Publish, which would panic on this nil receiver. A panic (not a
	// clean return) is this test's actual assertion: it proves the valid
	// shape passed validation and control reached the publish call.
	d := noopDispatcher(t)

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected a nil-pub panic proving the valid shape reached Publish, got none — validation silently rejected a valid callback")
		}
	}()
	_ = d.routeCallbackQuery(context.Background(), 1, joinGateCQ("jg:captcha:123"))
}
