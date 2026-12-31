package eventsmanager

// Regression tests for P0-5 (fix-INSPECTOR.md): a join request must
// never fail-open into approve — blacklist read error Nak-retries, a
// blacklisted user whose decline is suppressed (immune/dry-run) is
// held with an outcome, and immune/dry-run approval happens only when
// every read succeeded and was clear.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/publisher"
)

func TestDecideJoinRequest_NeverFailOpenApprove(t *testing.T) {
	cases := []struct {
		name string
		in   joinRequestInputs
		want joinRequestDecision
	}{
		{"blacklist error retries", joinRequestInputs{governed: true, blacklistErr: true}, joinNakRetry},
		{"blacklist error retries even immune", joinRequestInputs{governed: true, blacklistErr: true, suppression: "immune"}, joinNakRetry},
		{"banned ordinary declined", joinRequestInputs{governed: true, banned: true}, joinDecline},
		{"banned immune held not approved", joinRequestInputs{governed: true, banned: true, suppression: "immune"}, joinHold},
		{"banned dry-run held not approved", joinRequestInputs{governed: true, banned: true, suppression: "dry_run"}, joinHold},
		{"banned unknown held not approved", joinRequestInputs{governed: true, banned: true, suppression: "immunity_unknown"}, joinHold},
		{"emergency unknown retries", joinRequestInputs{governed: true, emergencyReject: true, emergencyKnown: false}, joinNakRetry},
		{"emergency active declined", joinRequestInputs{governed: true, emergencyReject: true, emergencyKnown: true, emergencyActive: true}, joinDecline},
		{"emergency inactive captcha", joinRequestInputs{governed: true, emergencyReject: true, emergencyKnown: true, captcha: true}, joinCaptcha},
		{"immune skips gate approved", joinRequestInputs{governed: true, suppression: "immune", captcha: true, emergencyReject: true, emergencyKnown: true, emergencyActive: true}, joinApprove},
		{"dry-run skips gate approved", joinRequestInputs{governed: true, suppression: "dry_run", captcha: true}, joinApprove},
		{"ordinary no gate approved", joinRequestInputs{governed: true}, joinApprove},
		{"ungoverned approved after clear blacklist", joinRequestInputs{governed: false}, joinApprove},
	}
	for _, tc := range cases {
		got, outcome := decideJoinRequest(tc.in)
		if got != tc.want {
			t.Errorf("%s: decision=%v outcome=%q, want %v", tc.name, got, outcome, tc.want)
		}
		if outcome == "" {
			t.Errorf("%s: outcome must be recorded", tc.name)
		}
	}
}

type fakeJoinMsg struct {
	data  []byte
	acked bool
	naked bool
}

func (m *fakeJoinMsg) Metadata() (*jetstream.MsgMetadata, error) {
	return &jetstream.MsgMetadata{}, nil
}
func (m *fakeJoinMsg) Data() []byte                     { return m.data }
func (m *fakeJoinMsg) Headers() nats.Header             { return nats.Header{} }
func (m *fakeJoinMsg) Subject() string                  { return "join_request" }
func (m *fakeJoinMsg) Reply() string                    { return "" }
func (m *fakeJoinMsg) Ack() error                       { m.acked = true; return nil }
func (m *fakeJoinMsg) DoubleAck(context.Context) error  { m.acked = true; return nil }
func (m *fakeJoinMsg) Nak() error                       { m.naked = true; return nil }
func (m *fakeJoinMsg) NakWithDelay(time.Duration) error { m.naked = true; return nil }
func (m *fakeJoinMsg) Term() error                      { return nil }
func (m *fakeJoinMsg) TermWithReason(string) error      { return nil }
func (m *fakeJoinMsg) InProgress() error                { return nil }

func joinRequestMsg(t *testing.T) *fakeJoinMsg {
	t.Helper()
	data, err := json.Marshal(models.ChatJoinRequestEvent{ChatID: -100123, UserID: 555})
	if err != nil {
		t.Fatal(err)
	}
	return &fakeJoinMsg{data: data}
}

// Settings read error / degraded snapshot / blacklist store unavailable:
// Nak for retry and publish nothing — never an approve.
func TestHandleJoinRequestMsg_UnknownReadsNakNoApprove(t *testing.T) {
	cases := map[string]*groupsettings.Snapshot{
		"degraded":                    {GroupID: -100123, Degraded: true},
		"mismatched":                  {GroupID: -999},
		"clear but blacklist unknown": {GroupID: -100123, Version: 1},
	}
	for name, snap := range cases {
		m, js := gateManager(snap, nil)
		msg := joinRequestMsg(t)
		m.handleJoinRequestMsg(context.Background(), msg)
		if !msg.naked || msg.acked {
			t.Errorf("%s: acked=%v naked=%v, want nak only", name, msg.acked, msg.naked)
		}
		if got := js.snapshot(); len(got) != 0 {
			t.Errorf("%s: published %d actions, want 0 (no approve/decline)", name, len(got))
		}
	}
	// Settings read error.
	js := &fakeJetStream{}
	m := &Manager{
		pub:      publisher.New(js, time.Second, logger.Nop()),
		settings: fakeSettings{snap: nil, err: errors.New("mongo down")},
		log:      logger.Nop(),
	}
	msg := joinRequestMsg(t)
	m.handleJoinRequestMsg(context.Background(), msg)
	if !msg.naked || msg.acked {
		t.Errorf("settings error: acked=%v naked=%v, want nak only", msg.acked, msg.naked)
	}
	if got := js.snapshot(); len(got) != 0 {
		t.Errorf("settings error: published %d actions, want 0", len(got))
	}
}
