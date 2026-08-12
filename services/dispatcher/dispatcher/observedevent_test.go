package dispatcher

import (
	"context"
	"encoding/json"
	"testing"
)

// observedevent_test.go covers plan 040 (Plan 011 Phase B, sub-step 1):
// MessageObservedEvent. observedMessageKind is pure and tested directly
// here; publishMessageObserved itself needs a live/mockable
// *publisher.Publisher (backed by jetstream.JetStream, no lightweight test
// double exists in this package today), so its coverage is the
// gate-off behavioral proof below instead.

func TestObservedMessageKind(t *testing.T) {
	d := &Dispatcher{}
	raw := json.RawMessage(`{}`)

	cases := []struct {
		name string
		m    *rawMessage
		want string
	}{
		{"poll", &rawMessage{Poll: &raw}, "poll"},
		{"contact", &rawMessage{Contact: &raw}, "contact"},
		{"location", &rawMessage{Location: &raw}, "location"},
		{"dice", &rawMessage{Dice: &raw}, "dice"},
		{"venue", &rawMessage{Venue: &raw}, "venue"},
		{"game", &rawMessage{Game: &raw}, "game"},
		{"story", &rawMessage{Story: &raw}, "story"},
		{"giveaway", &rawMessage{Giveaway: &raw}, "giveaway"},
		{"giveaway_created", &rawMessage{GiveawayCreated: &raw}, "giveaway"},
		{"checklist", &rawMessage{Checklist: &raw}, "checklist"},
		{"checklist_tasks_done", &rawMessage{ChecklistTasksDone: &raw}, "checklist"},
		{"photo", &rawMessage{Photo: []json.RawMessage{raw}}, "photo"},
		{"video", &rawMessage{Video: &raw}, "video"},
		{"text", &rawMessage{Text: "hello"}, "text"},
		{"other", &rawMessage{}, "other"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := d.observedMessageKind(c.m); got != c.want {
				t.Errorf("observedMessageKind(%s) = %q, want %q", c.name, got, c.want)
			}
		})
	}
}

// TestRouteMessage_ObservedEventDisabledByDefault_NeverTouchesPub proves
// the gate: with publishObservedEvents left at its zero value (false, same
// as New()'s own default), routeMessage never calls d.pub, so a nil
// *publisher.Publisher (noopDispatcher's own shape) never panics — the
// actual proof this ships disabled without a live publisher configured.
func TestRouteMessage_ObservedEventDisabledByDefault_NeverTouchesPub(t *testing.T) {
	d := noopDispatcher(t)
	if d.publishObservedEvents {
		t.Fatal("noopDispatcher must not have publishObservedEvents set — this test exists to prove the disabled-by-default gate")
	}
	if err := d.routeMessage(context.Background(), 1, baselineDiceMessage(), "bot1", observationKindCreated); err != nil {
		t.Fatalf("routeMessage: %v", err)
	}
}
