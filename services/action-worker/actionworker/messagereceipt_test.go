package actionworker

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/publisher"
)

// messagereceipt_test.go: Lever 2 batching (Bucket C item 3, this task)
// changed recordMessageReceipt from a synchronous w.pg.CreateMessageReceipt
// call into a best-effort w.pub.Publish — see that function's own doc
// comment. What's tested here: the no-op guards (a misconfigured/
// nil-dependency Worker can never panic), the actual publish happening with
// correct fields when w.pub is set (w.pg is no longer even consulted by
// this function — messagereceiptbatch.go's own consumer is what needs
// Postgres now), and resolveMessageLifetimePolicy's/surfaceForAction's pure
// logic, which is the actual policy-resolution value this file adds on top
// of plans 057-059's already-tested precedence chain.
//
// fakeJetStream is the same "embed the interface, override only
// PublishMsgAsync" trick dispatcher's own recordgroupmember_test.go uses,
// duplicated here since it's package-private there.

type fakeJetStream struct {
	jetstream.JetStream
	mu        sync.Mutex
	published []fakePublishedMsg
}

type fakePublishedMsg struct {
	subject string
	data    []byte
}

func (f *fakeJetStream) PublishMsgAsync(msg *nats.Msg, _ ...jetstream.PublishOpt) (jetstream.PubAckFuture, error) {
	f.mu.Lock()
	f.published = append(f.published, fakePublishedMsg{subject: msg.Subject, data: msg.Data})
	f.mu.Unlock()
	return &fakePubAckFuture{msg: msg}, nil
}

func (f *fakeJetStream) snapshot() []fakePublishedMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakePublishedMsg, len(f.published))
	copy(out, f.published)
	return out
}

type fakePubAckFuture struct{ msg *nats.Msg }

func (f *fakePubAckFuture) Ok() <-chan *jetstream.PubAck {
	ch := make(chan *jetstream.PubAck, 1)
	ch <- &jetstream.PubAck{}
	return ch
}
func (f *fakePubAckFuture) Err() <-chan error { return make(chan error) }
func (f *fakePubAckFuture) Msg() *nats.Msg    { return f.msg }

func TestRecordMessageReceipt_NilPubNoPanic(t *testing.T) {
	w := &Worker{log: logger.Nop()}
	// pub is nil — must return immediately, no panic.
	w.recordMessageReceipt(context.Background(), models.ActionRequest{Action: models.ActionSendMessage, GroupID: -100123}, TelegramMessageRef{ChatID: -100123, MessageID: 1})
}

func TestRecordMessageReceipt_ZeroMessageIDNoOp(t *testing.T) {
	// pub is nil too, but MessageID==0 must short-circuit before pub is even
	// consulted — proven by this not panicking despite w.pub being nil,
	// same as the test above, but exercising the OTHER guard clause.
	w := &Worker{log: logger.Nop()}
	w.recordMessageReceipt(context.Background(), models.ActionRequest{Action: models.ActionSendMessage, GroupID: -100123}, TelegramMessageRef{})
}

// TestRecordMessageReceipt_PublishesEventWithoutNeedingPG proves the actual
// behavior change this task makes: w.pg is left nil here on purpose, and
// the publish still happens — Postgres availability is now
// messagereceiptbatch.go's own consumer's concern, not this call site's.
func TestRecordMessageReceipt_PublishesEventWithoutNeedingPG(t *testing.T) {
	js := &fakeJetStream{}
	w := &Worker{
		pub:                         publisher.New(js, time.Second, logger.Nop()),
		messageCleanupDeadlineAfter: 24 * time.Hour,
		log:                         logger.Nop(),
	}

	req := models.ActionRequest{Action: models.ActionSendMessage, GroupID: -100123}
	sentAt := time.Date(2026, 8, 7, 12, 0, 0, 0, time.UTC)
	sentRef := TelegramMessageRef{ChatID: -100123, MessageID: 999, SenderBotID: 42, SentAt: sentAt}

	w.recordMessageReceipt(context.Background(), req, sentRef)

	got := js.snapshot()
	if len(got) != 1 {
		t.Fatalf("published %d messages, want exactly 1", len(got))
	}
	if got[0].subject != models.SubjectMessageReceiptRecorded {
		t.Errorf("subject = %q, want %q", got[0].subject, models.SubjectMessageReceiptRecorded)
	}
	var evt models.MessageReceiptRecordedEvent
	if err := json.Unmarshal(got[0].data, &evt); err != nil {
		t.Fatalf("unmarshal published payload: %v", err)
	}
	if evt.ChatID != sentRef.ChatID || evt.MessageID != sentRef.MessageID || evt.SenderBotID != sentRef.SenderBotID {
		t.Errorf("event chat/message/bot = %d/%d/%d, want %d/%d/%d", evt.ChatID, evt.MessageID, evt.SenderBotID, sentRef.ChatID, sentRef.MessageID, sentRef.SenderBotID)
	}
	if evt.Surface != "send_message" {
		t.Errorf("event Surface = %q, want %q", evt.Surface, "send_message")
	}
	if evt.DeadlineAfterSecs != int64((24 * time.Hour).Seconds()) {
		t.Errorf("event DeadlineAfterSecs = %d, want %d", evt.DeadlineAfterSecs, int64((24 * time.Hour).Seconds()))
	}
}

func TestSurfaceForAction(t *testing.T) {
	if got := surfaceForAction(models.ActionSendPhoto); got != "send_photo" {
		t.Errorf("surfaceForAction(ActionSendPhoto) = %q, want send_photo", got)
	}
	if got := surfaceForAction(models.ActionSendMessage); got != "send_message" {
		t.Errorf("surfaceForAction(ActionSendMessage) = %q, want send_message", got)
	}
	// Any other action type (this function is only ever called for the
	// two send types execute() populates a sentRef for, but the function
	// itself must still degrade sanely rather than panic if that
	// invariant is ever violated).
	if got := surfaceForAction(models.ActionWarn); got != "send_message" {
		t.Errorf("surfaceForAction(ActionWarn) = %q, want the send_message default", got)
	}
}

// TestResolveMessageLifetimePolicy_NilSettingsUsesDatabaseDefault pins
// DefaultAutoDeleteSecs' own live value (changed 180 -> 0, i.e. "keep
// forever", on 2026-08-29 — see that constant's doc comment for the real
// user report this fixed) — asserting whatever it resolves to, in a
// contract-preserving way, rather than hardcoding "must have a positive
// DeleteAfterSeconds" the way this test used to (that assumption was only
// ever true because the old default happened to be positive).
func TestResolveMessageLifetimePolicy_NilSettingsUsesDatabaseDefault(t *testing.T) {
	w := &Worker{log: logger.Nop()} // settings is nil
	got := w.resolveMessageLifetimePolicy(context.Background(), -100123)
	secs := groupsettings.DefaultAutoDeleteSecs
	want := groupsettings.LegacyAutoDeleteSecsToPolicy(&secs)
	if got.Mode != want.Mode {
		t.Errorf("Mode = %q, want %q", got.Mode, want.Mode)
	}
	switch {
	case want.DeleteAfterSeconds == nil:
		if got.DeleteAfterSeconds != nil {
			t.Errorf("DeleteAfterSeconds = %v, want nil (keep)", *got.DeleteAfterSeconds)
		}
	case got.DeleteAfterSeconds == nil || *got.DeleteAfterSeconds != *want.DeleteAfterSeconds:
		t.Errorf("DeleteAfterSeconds = %v, want %v", got.DeleteAfterSeconds, want.DeleteAfterSeconds)
	}
}

// TestRecordMessageReceipt_DeleteDueAtComputation is a pure-logic proof of
// the DeleteAfterSeconds -> DeleteDueAt arithmetic recordMessageReceipt
// performs, exercised directly against groupsettings.ToTelegramUILifetime
// (already unit-tested on its own in plan 057, this just confirms the
// composition this file adds is correct) rather than through the full
// (pg-dependent) recordMessageReceipt call.
func TestRecordMessageReceipt_DeleteDueAtComputation(t *testing.T) {
	secs := 60
	policy := groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeDeleteAfter, DeleteAfterSeconds: &secs}
	tg, err := groupsettings.ToTelegramUILifetime(policy)
	if err != nil {
		t.Fatalf("ToTelegramUILifetime: %v", err)
	}
	if tg.Permanent {
		t.Fatal("delete_after policy must not resolve to Permanent")
	}
	sentAt := time.Date(2026, 8, 7, 12, 0, 0, 0, time.UTC)
	due := sentAt.Add(time.Duration(tg.AfterSeconds) * time.Second)
	want := time.Date(2026, 8, 7, 12, 1, 0, 0, time.UTC)
	if !due.Equal(want) {
		t.Errorf("computed DeleteDueAt = %v, want %v", due, want)
	}
}
