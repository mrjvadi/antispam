package msganalyzer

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

// archiveviolations_test.go covers Lever 2 batching's Bucket C item 1:
// archiveViolations no longer calls a.mongo.SaveViolationEvidence directly
// — it publishes a models.ViolationEvidenceRecordedEvent per violation
// instead (violationevidencebatch.go's own consumer writes it later).
// a.pub is a concrete *publisher.Publisher wrapping a jetstream.JetStream
// interface, same situation dispatcher's own recordgroupmember_test.go
// already solved — fakeJetStream below is the identical "embed the
// interface, override only PublishMsgAsync" trick, duplicated here (not
// imported) since it's package-private in the dispatcher package.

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

func TestArchiveViolations_PublishesEvidenceEventsInsteadOfMongo(t *testing.T) {
	js := &fakeJetStream{}
	a := &Analyzer{
		pub: publisher.New(js, time.Second, logger.Nop()),
		log: logger.Nop(),
		// mongo left nil on purpose: proves the evidence publish path does
		// not depend on a.mongo being configured (see publishViolationEvidence's
		// own doc comment) — only ArchiveMessage below would need it, and no
		// violation here should hit that guard's absence as a failure.
	}

	event := models.TextEvent{ChatID: -100, UserID: 55, MessageID: 999, Text: "spam"}
	violations := []models.Violation{
		{Type: models.ViolationLink, Detail: "d1", Severity: 2},
		{Type: models.ViolationProfanity, Detail: "d2", Severity: 1},
	}

	a.archiveViolations(context.Background(), event, "hash123", violations, "v1")

	got := js.snapshot()
	if len(got) != len(violations) {
		t.Fatalf("published %d messages, want %d (one per violation)", len(got), len(violations))
	}
	for i, msg := range got {
		if msg.subject != models.SubjectViolationEvidenceRecorded {
			t.Errorf("message %d subject = %q, want %q", i, msg.subject, models.SubjectViolationEvidenceRecorded)
		}
		var evt models.ViolationEvidenceRecordedEvent
		if err := json.Unmarshal(msg.data, &evt); err != nil {
			t.Fatalf("unmarshal published payload %d: %v", i, err)
		}
		if evt.GroupID != event.ChatID || evt.UserID != event.UserID || evt.RefMessageID != event.MessageID {
			t.Errorf("message %d group/user/ref = %d/%d/%d, want %d/%d/%d", i, evt.GroupID, evt.UserID, evt.RefMessageID, event.ChatID, event.UserID, event.MessageID)
		}
		if evt.ViolationType != string(violations[i].Type) || evt.Detail != violations[i].Detail || evt.Severity != violations[i].Severity {
			t.Errorf("message %d violation fields = %+v, want to match violations[%d] = %+v", i, evt, i, violations[i])
		}
		if evt.SourceService != "message-analyzer" {
			t.Errorf("message %d SourceService = %q, want %q", i, evt.SourceService, "message-analyzer")
		}
		if evt.NormalizerVersion != "v1" {
			t.Errorf("message %d NormalizerVersion = %q, want %q", i, evt.NormalizerVersion, "v1")
		}
	}
}

func TestArchiveViolations_NoViolationsPublishesNothing(t *testing.T) {
	js := &fakeJetStream{}
	a := &Analyzer{
		pub: publisher.New(js, time.Second, logger.Nop()),
		log: logger.Nop(),
	}

	a.archiveViolations(context.Background(), models.TextEvent{ChatID: -100, UserID: 1}, "hash", nil, "v1")

	if got := len(js.snapshot()); got != 0 {
		t.Errorf("published %d messages for zero violations, want 0", got)
	}
}

func TestArchiveViolations_NilPubNoop(t *testing.T) {
	// Mirrors recordgroupmember_test.go's TestRecordGroupMember_NilPubOrRedisNoops
	// assumption: archiveViolations must not panic when a.pub is nil.
	a := &Analyzer{log: logger.Nop()}
	violations := []models.Violation{{Type: models.ViolationLink, Severity: 1}}
	a.archiveViolations(context.Background(), models.TextEvent{ChatID: -100, UserID: 1}, "hash", violations, "v1")
	// Reaching this line without panicking is the proof.
}
