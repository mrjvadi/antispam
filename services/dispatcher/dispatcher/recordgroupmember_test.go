package dispatcher

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/publisher"
)

// recordgroupmember_test.go covers plan 091 phase 3 item 4: recordGroupMember
// no longer calls d.pg.UpsertGroupMemberBatch directly — it publishes a
// models.GroupMemberSeenEvent instead, gated by the exact same
// TryClaimGroupMemberSeen throttle as before. d.pub is a concrete
// *publisher.Publisher wrapping a jetstream.JetStream interface, and no
// lightweight fake for it exists anywhere in this codebase yet (see
// observedevent_test.go's own doc comment: other dispatcher tests just prove
// a nil d.pub is never reached instead) — fakeJetStream below fills that gap
// via the same "embed the interface, override only the one method exercised"
// trick, so this can assert on the actual published subject/payload rather
// than only "did/didn't panic".
//
// The Redis half needs a real (or skipped) local Redis, same as
// botpermscache_test.go right above this file in the same package — reusing
// its own realBotPermsTestRedis/testGroupID helpers rather than duplicating
// them a second time in this package.

// fakeJetStream implements jetstream.JetStream by embedding the interface
// (nil) and overriding only PublishMsgAsync, the single method
// publisher.Publisher.Publish ever calls — any other method being invoked
// would nil-panic, which would itself be a signal that this test's
// assumptions about Publisher's own implementation changed.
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

// fakePubAckFuture always resolves Ok immediately — Publisher.Publish
// selects on Ok()/Err()/ctx.Done(), so Ok() must deliver synchronously (a
// channel with the value already buffered) for Publish to return promptly
// without relying on a timeout race.
type fakePubAckFuture struct{ msg *nats.Msg }

func (f *fakePubAckFuture) Ok() <-chan *jetstream.PubAck {
	ch := make(chan *jetstream.PubAck, 1)
	ch <- &jetstream.PubAck{}
	return ch
}
func (f *fakePubAckFuture) Err() <-chan error { return make(chan error) }
func (f *fakePubAckFuture) Msg() *nats.Msg    { return f.msg }

func TestRecordGroupMember_PublishesEventOnClaimSuccess(t *testing.T) {
	redis := realBotPermsTestRedis(t)
	js := &fakeJetStream{}
	d := &Dispatcher{
		redis:              redis,
		pub:                publisher.New(js, time.Second, logger.Nop()),
		groupMemberSeenTTL: time.Minute,
		log:                logger.Nop(),
	}

	groupID := testGroupID()
	userID := testGroupID() // distinct fresh int64, same helper
	chat := rawChat{ID: groupID, Title: "Test Group", Username: "testgroup"}
	u := &rawUser{ID: userID, Username: "tester", FirstName: "Test", LastName: "User"}

	d.recordGroupMember(context.Background(), 42, 7, chat, u)

	got := js.snapshot()
	if len(got) != 1 {
		t.Fatalf("published %d messages, want exactly 1", len(got))
	}
	if got[0].subject != models.SubjectGroupMemberSeen {
		t.Errorf("subject = %q, want %q", got[0].subject, models.SubjectGroupMemberSeen)
	}
	var evt models.GroupMemberSeenEvent
	if err := json.Unmarshal(got[0].data, &evt); err != nil {
		t.Fatalf("unmarshal published payload: %v", err)
	}
	if evt.GroupID != groupID || evt.UserID != userID {
		t.Errorf("event group/user = %d/%d, want %d/%d", evt.GroupID, evt.UserID, groupID, userID)
	}
	if evt.GroupTitle != "Test Group" || evt.GroupUsername != "testgroup" {
		t.Errorf("event group title/username = %q/%q, want %q/%q", evt.GroupTitle, evt.GroupUsername, "Test Group", "testgroup")
	}
	if evt.Username != "tester" || evt.FirstName != "Test" || evt.LastName != "User" {
		t.Errorf("event user fields = %+v, unexpected", evt)
	}
	if evt.Envelope.TelegramID != 42 || evt.Envelope.BotID != 7 {
		t.Errorf("envelope telegram/bot id = %d/%d, want 42/7", evt.Envelope.TelegramID, evt.Envelope.BotID)
	}
}

func TestRecordGroupMember_DoesNotPublishWhenClaimAlreadyHeld(t *testing.T) {
	redis := realBotPermsTestRedis(t)
	js := &fakeJetStream{}
	d := &Dispatcher{
		redis:              redis,
		pub:                publisher.New(js, time.Second, logger.Nop()),
		groupMemberSeenTTL: time.Minute,
		log:                logger.Nop(),
	}

	groupID := testGroupID()
	userID := testGroupID()
	chat := rawChat{ID: groupID, Title: "Test Group"}
	u := &rawUser{ID: userID, Username: "tester"}
	ctx := context.Background()

	d.recordGroupMember(ctx, 1, 1, chat, u)
	if got := len(js.snapshot()); got != 1 {
		t.Fatalf("after first call: published %d messages, want exactly 1", got)
	}

	// Same (group, user) pair again, well within groupMemberSeenTTL — the
	// claim must fail this time (TryClaimGroupMemberSeen is a Redis SETNX
	// under the hood), so recordGroupMember must not publish a second
	// event.
	d.recordGroupMember(ctx, 2, 1, chat, u)
	if got := len(js.snapshot()); got != 1 {
		t.Errorf("after second call within TTL: published %d messages total, want still exactly 1 (no publish on a failed claim)", got)
	}
}

func TestRecordGroupMember_NilPubOrRedisNoops(t *testing.T) {
	// Mirrors joingate_test.go's noopDispatcher assumption: recordGroupMember
	// must return immediately (no panic) when either dependency is nil,
	// since several existing tests construct a bare &Dispatcher{} and rely
	// on this guard never being reached the other way.
	d := &Dispatcher{log: logger.Nop()}
	d.recordGroupMember(context.Background(), 1, 1, rawChat{ID: 1}, &rawUser{ID: 1})
	// Reaching this line without panicking is the proof.
}
