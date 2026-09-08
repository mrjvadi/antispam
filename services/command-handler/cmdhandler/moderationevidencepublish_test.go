package cmdhandler

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/redis/go-redis/v9"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// moderationevidencepublish_test.go covers Lever 2 batching's Bucket C item
// 2: recordModerationEvidence no longer calls h.pg.RecordModerationEvidence
// directly — it publishes a models.ModerationEvidenceRecordedEvent instead
// (moderationevidencebatch.go's own consumer writes it later). h.pub is a
// concrete *publisher.Publisher wrapping a jetstream.JetStream interface,
// same situation dispatcher's own recordgroupmember_test.go already
// solved — fakeJetStream below is the identical "embed the interface,
// override only PublishMsgAsync" trick, duplicated here since it's
// package-private in the dispatcher package. The Redis half needs a real
// (or skipped) local Redis, same convention as dispatcher's
// botpermscache_test.go realBotPermsTestRedis.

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

func realModerationEvidenceTestRedis(t *testing.T) *redisstore.Store {
	t.Helper()
	addr := "localhost:6379"
	client := redis.NewClient(&redis.Options{Addr: addr, DialTimeout: time.Second})
	if err := client.Ping(context.Background()).Err(); err != nil {
		client.Close()
		t.Skipf("Redis not available: %v", err)
	}
	client.Close()
	return redisstore.New(addr, "", 0, 0, 0)
}

func TestRecordModerationEvidence_PublishesEventWhenFeaturesBuffered(t *testing.T) {
	redisStore := realModerationEvidenceTestRedis(t)
	js := &fakeJetStream{}
	pg, err := pgstore.New(logger.Nop())
	if err != nil {
		t.Fatalf("pgstore.New: %v", err)
	}
	defer pg.Close()

	h := &Handler{
		redis: redisStore,
		pg:    pg,
		pub:   publisher.New(js, time.Second, logger.Nop()),
		log:   logger.Nop(),
	}

	groupID := time.Now().UnixNano()
	userID := groupID + 1
	adminID := groupID + 2

	if err := redisStore.PushRecentFeatures(context.Background(), groupID, userID, redisstore.MessageFeatures{
		MessageID: 1, Domains: []string{"spam.example"},
	}, 10, time.Minute); err != nil {
		t.Fatalf("PushRecentFeatures: %v", err)
	}

	h.recordModerationEvidence(context.Background(), groupID, userID, adminID, "ban")

	got := js.snapshot()
	if len(got) != 1 {
		t.Fatalf("published %d messages, want exactly 1", len(got))
	}
	if got[0].subject != models.SubjectModerationEvidenceRecorded {
		t.Errorf("subject = %q, want %q", got[0].subject, models.SubjectModerationEvidenceRecorded)
	}
	var evt models.ModerationEvidenceRecordedEvent
	if err := json.Unmarshal(got[0].data, &evt); err != nil {
		t.Fatalf("unmarshal published payload: %v", err)
	}
	if evt.GroupID != groupID || evt.UserID != userID || evt.AdminID != adminID {
		t.Errorf("event group/user/admin = %d/%d/%d, want %d/%d/%d", evt.GroupID, evt.UserID, evt.AdminID, groupID, userID, adminID)
	}
	if evt.Action != "ban" {
		t.Errorf("event Action = %q, want %q", evt.Action, "ban")
	}
	if len(evt.Features) == 0 {
		t.Error("event Features is empty, want the pushed feature snapshot")
	}
}

func TestRecordModerationEvidence_NoBufferedFeaturesPublishesNothing(t *testing.T) {
	redisStore := realModerationEvidenceTestRedis(t)
	js := &fakeJetStream{}
	pg, err := pgstore.New(logger.Nop())
	if err != nil {
		t.Fatalf("pgstore.New: %v", err)
	}
	defer pg.Close()

	h := &Handler{
		redis: redisStore,
		pg:    pg,
		pub:   publisher.New(js, time.Second, logger.Nop()),
		log:   logger.Nop(),
	}

	groupID := time.Now().UnixNano()
	userID := groupID + 1

	// Nothing pushed to the recent-features buffer for this (group, user).
	h.recordModerationEvidence(context.Background(), groupID, userID, groupID+2, "ban")

	if got := len(js.snapshot()); got != 0 {
		t.Errorf("published %d messages with no buffered features, want 0", got)
	}
}

// TestRecordModerationEvidence_NilDepsNoop mirrors
// recordgroupmember_test.go's TestRecordGroupMember_NilPubOrRedisNoops
// assumption: recordModerationEvidence must return immediately (no panic)
// when any of its required dependencies is nil.
func TestRecordModerationEvidence_NilDepsNoop(t *testing.T) {
	h := &Handler{log: logger.Nop()}
	h.recordModerationEvidence(context.Background(), 1, 1, 1, "ban")
	// Reaching this line without panicking is the proof.
}
